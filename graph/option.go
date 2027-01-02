package graph

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// instance is a filter which is allocated, in an FFmpeg graph of its own, but
// isn't initialized, so that its options can be read and set
type instance struct {
	filter  *ff.AVFilter
	graph   *ff.AVFilterGraph
	ctx     *ff.AVFilterContext
	options []*option
}

// option is one of an instance's options, with its aliases
type option struct {
	*ff.AVOption
	obj     unsafe.Pointer // The filter's context, or one of its children
	class   string         // The object's class, when it isn't the filter's own
	aliases []string
}

// loggedError is an error whose text is what FFmpeg logged
type loggedError struct {
	error
	text string
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newInstance(name, filter string) (*instance, error) {
	f, err := getFilter(filter)
	if err != nil {
		return nil, err
	}
	i := &instance{filter: f}
	if i.graph = ff.AVFilterGraph_alloc(); i.graph == nil {
		return nil, gomedia.ErrInternalError.With("unable to allocate a filter graph")
	}

	// One thread, or allocating a filter starts one for each processor
	if err := ff.AVUtil_opt_set(unsafe.Pointer(i.graph), "threads", "1", 0); err != nil {
		i.close()
		return nil, gomedia.ErrInternalError.Withf("unable to set the filter graph's threads: %v", err)
	}
	if i.ctx = ff.AVFilterGraph_alloc_filter(i.graph, i.filter, name); i.ctx == nil {
		i.close()
		return nil, gomedia.ErrInternalError.Withf("unable to allocate filter %q", filter)
	}

	// The filter's own options, those of its children, then every filter's
	root := unsafe.Pointer(i.ctx)
	for child := ff.AVUtil_opt_child_next(root, nil); child != nil; child = ff.AVUtil_opt_child_next(root, child) {
		i.addOptions(child, "")
		i.addChildren(child)
	}
	i.addOptions(root, ff.AVUtil_opt_class(root).Name())
	return i, nil
}

func newNodeInstance(node schema.Node) (*instance, error) {
	if err := node.Validate(); err != nil {
		return nil, err
	} else if node.Type != schema.NodeFilter {
		return nil, gomedia.ErrBadParameter.Withf("%s: a %s isn't a filter", node.Name, node.Type)
	}
	return newInstance(node.Name, node.Filter)
}

func (i *instance) close() {
	quiet(func() { ff.AVFilterGraph_free(i.graph) })
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - ERROR

func (e *loggedError) Error() string {
	return e.text
}

func (e *loggedError) Unwrap() error {
	return e.error
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - INSTANCE

func (i *instance) addChildren(obj unsafe.Pointer) {
	for child := ff.AVUtil_opt_child_next(obj, nil); child != nil; child = ff.AVUtil_opt_child_next(obj, child) {
		i.addOptions(child, ff.AVUtil_opt_class(child).Name())
		i.addChildren(child)
	}
}

// addOptions adds an object's options, except those which can't be set by
// name on the filter
func (i *instance) addOptions(obj unsafe.Pointer, class string) {
	for _, opt := range ff.AVUtil_opt_list(obj) {
		if opt.Type() == ff.AV_OPT_TYPE_CONST || opt.Flags()&ff.AV_OPT_FLAG_READONLY != 0 {
			continue
		}
		if opt.Name() == "enable" && obj == unsafe.Pointer(i.ctx) && i.filter.Flags()&ff.AVFILTER_FLAG_SUPPORT_TIMELINE == 0 {
			continue
		}
		// FFmpeg looks for a name in the children first
		if found, _ := i.find(opt.Name()); found != opt {
			continue
		}
		if other := i.option(obj, opt); other != nil {
			other.aliases = append(other.aliases, opt.Name())
		} else {
			i.options = append(i.options, &option{AVOption: opt, obj: obj, class: class})
		}
	}
}

// find returns the option which FFmpeg sets for a name, and its object
func (i *instance) find(name string) (*ff.AVOption, unsafe.Pointer) {
	return ff.AVUtil_opt_find2(unsafe.Pointer(i.ctx), name, "", 0, ff.AV_OPT_SEARCH_CHILDREN)
}

// option returns the instance's option which is stored where an object's
// option is, which makes them aliases, or nil
func (i *instance) option(obj unsafe.Pointer, opt *ff.AVOption) *option {
	for _, other := range i.options {
		if other.obj == obj && other.Offset() == opt.Offset() && other.Type() == opt.Type() {
			return other
		}
	}
	return nil
}

// positions returns the names of the options which can be given by position,
// in order, as FFmpeg's ff_filter_opt_parse does: the filter's own, without
// an alias which follows its option
func (i *instance) positions() []string {
	var result []string
	offset := -1
	for _, opt := range ff.AVUtil_opt_list_from_class(i.filter.PrivClass()) {
		if opt.Type() == ff.AV_OPT_TYPE_CONST || opt.Offset() == offset {
			continue
		}
		offset = opt.Offset()
		result = append(result, opt.Name())
	}
	return result
}

// resolve returns a node's options with the names of the filter's options,
// and an error for those which it doesn't have
func (i *instance) resolve(node schema.Node) ([]schema.Option, error) {
	var errs error
	var positions []string
	result := make([]schema.Option, 0, len(node.Options))
	for n, opt := range node.Options {
		name := opt.Name
		if name == "" {
			if n == 0 {
				positions = i.positions()
			}
			if n >= len(positions) {
				errs = errors.Join(errs, gomedia.ErrBadParameter.Withf("%s: %s has %d options which can be given by position, so there's none for %q", node.Name, node.Filter, len(positions), opt.Value))
				continue
			}
			name = positions[n]
		}
		var other *option
		if found, obj := i.find(name); found != nil {
			other = i.option(obj, found)
		}
		if other == nil {
			errs = errors.Join(errs, gomedia.ErrBadParameter.Withf("%s: %s has no option %q", node.Name, node.Filter, name))
			continue
		}
		result = append(result, schema.Opt(other.Name(), opt.Value))
	}
	return result, errs
}

// set sets options which have been resolved, and returns an error for each
// value which isn't valid
func (i *instance) set(node schema.Node, opts []schema.Option) error {
	var errs error
	for _, opt := range opts {
		if strings.ContainsRune(opt.Value, 0) {
			errs = errors.Join(errs, gomedia.ErrBadParameter.Withf("%s: option %q: the value has a zero byte", node.Name, opt.Name))
		} else if err := logged(func() error {
			return ff.AVUtil_opt_set(unsafe.Pointer(i.ctx), opt.Name, opt.Value, ff.AV_OPT_SEARCH_CHILDREN)
		}); err != nil {
			errs = errors.Join(errs, gomedia.ErrBadParameter.Withf("%s: option %q: invalid value %q: %v", node.Name, opt.Name, opt.Value, err))
		}
	}
	return errs
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - OPTION

func (o *option) schema() schema.FilterOption {
	result := schema.FilterOption{
		Name:       o.Name(),
		Aliases:    o.aliases,
		Help:       o.Help(),
		Type:       o.Type().String(),
		Runtime:    o.Flags()&ff.AV_OPT_FLAG_RUNTIME_PARAM != 0,
		Deprecated: o.Flags()&ff.AV_OPT_FLAG_DEPRECATED != 0,
		Class:      o.class,
	}

	// The range, where it's a number's
	isNumber := false
	switch o.Type() &^ ff.AV_OPT_TYPE_FLAG_ARRAY {
	case ff.AV_OPT_TYPE_INT, ff.AV_OPT_TYPE_INT64, ff.AV_OPT_TYPE_UINT, ff.AV_OPT_TYPE_UINT64,
		ff.AV_OPT_TYPE_FLOAT, ff.AV_OPT_TYPE_DOUBLE, ff.AV_OPT_TYPE_RATIONAL, ff.AV_OPT_TYPE_DURATION:
		isNumber = true
		result.Min, result.Max = finite(o.Min()), finite(o.Max())
	}

	// The named values, which may be shared with options that have another
	// range
	for _, value := range ff.AVUtil_opt_list_consts_from_class(ff.AVUtil_opt_class(o.obj), o.Unit()) {
		v, _ := value.DefaultVal().(int64)
		if isNumber && (float64(v) < o.Min() || float64(v) > o.Max()) {
			continue
		}
		result.Values = append(result.Values, schema.FilterValue{Name: value.Name(), Help: value.Help(), Value: v})
	}

	result.Default = o.defaultText(result.Values)
	return result
}

// defaultText returns the default value as text which can be set, with the
// names of values where there are some. It's empty when there's no default,
// or it's one which can't be set, such as a size of zero for "not set". It's
// called before the option is set.
func (o *option) defaultText(values []schema.FilterValue) string {
	switch v := o.DefaultVal().(type) {
	case float64:
		return floatText(v, 64)
	case float32:
		// The shortest text for a float may round to outside the range
		text := floatText(float64(v), 32)
		if f, _ := strconv.ParseFloat(text, 64); f > o.Max() || f < o.Min() {
			return floatText(min(max(float64(v), o.Min()), o.Max()), 64)
		}
		return text
	case ff.AVRational:
		// Such as 0/0, which FFmpeg 9 has for "not set"
		if v.Den() == 0 {
			return ""
		}
	case int64:
		for _, value := range values {
			if value.Value == v {
				return value.Name
			}
		}
	case uint:
		if o.Type() == ff.AV_OPT_TYPE_FLAGS {
			return flagsText(int64(v), values)
		}
	}
	var text string
	var err error
	quiet(func() { text, err = ff.AVUtil_opt_get(o.obj, o.Name(), 0) })
	if err != nil {
		return ""
	}
	switch o.Type() {
	case ff.AV_OPT_TYPE_IMAGE_SIZE:
		if text == "0x0" {
			return ""
		}
	case ff.AV_OPT_TYPE_CHLAYOUT:
		if text == "0 channels" {
			return ""
		}
	case ff.AV_OPT_TYPE_DURATION:
		if text == "INT64_MAX" || text == "INT64_MIN" {
			return ""
		}
	}
	return text
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// logged calls a function, and when it returns an error, returns what FFmpeg
// logged, which says more than the error does, rather than printing it
func logged(fn func() error) error {
	var err error
	lines := quiet(func() { err = fn() })
	return logError(err, lines)
}

// tried calls a function which opens an encoder as logged does, except that an error of
// the profile's own, such as an option which the encoder doesn't have, is returned as it is
func tried(fn func() error) error {
	var err error
	lines := quiet(func() { err = fn() })
	if errors.Is(err, gomedia.ErrBadParameter) {
		return err
	}
	return logError(err, lines)
}

// reported calls a function as logged does, but only for the errors which
// FFmpeg logs: the rest, such as an encoder's warnings, are logged as usual
func reported(fn func() error) error {
	var err error
	lines := ff.AVUtil_log_capture(ff.AV_LOG_ERROR, func() { err = fn() })
	return logError(err, lines)
}

// logError returns an error with the text which FFmpeg logged for it, if there
// is any
func logError(err error, lines []ff.AVLogLine) error {
	if err == nil {
		return nil
	}
	messages := make([]string, 0, len(lines))
	for _, line := range lines {
		if line.Message != "" {
			messages = append(messages, line.Message)
		}
	}
	if len(messages) == 0 {
		return err
	}
	return &loggedError{error: err, text: strings.Join(messages, "; ")}
}

// quiet calls a function without printing what FFmpeg logs, such as a
// filter's statistics when it's freed without having had a frame, and returns
// the errors
func quiet(fn func()) []ff.AVLogLine {
	return slices.DeleteFunc(ff.AVUtil_log_capture_only(ff.AV_LOG_ERROR, fn), func(line ff.AVLogLine) bool {
		return line.Message == ""
	})
}

// flagsText returns the names of flags, joined with "+", or their number when
// they don't all have one
func flagsText(flags int64, values []schema.FilterValue) string {
	for _, value := range values {
		if value.Value == flags {
			return value.Name
		}
	}
	var names []string
	rest := flags
	for _, value := range values {
		if value.Value != 0 && rest&value.Value == value.Value {
			names = append(names, value.Name)
			rest &^= value.Value
		}
	}
	if rest != 0 || len(names) == 0 {
		return strconv.FormatInt(flags, 10)
	}
	return strings.Join(names, "+")
}

func floatText(v float64, bits int) string {
	if finite(v) == nil {
		return ""
	}
	return strconv.FormatFloat(v, 'g', -1, bits)
}

// finite returns a number, or nil when it can't be in JSON
func finite(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
