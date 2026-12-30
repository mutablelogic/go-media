// Package graph has a graph of sources, FFmpeg's filters and targets, whose
// structure is in graph/schema, and what FFmpeg knows about its filters:
// which are built in, and their options and pads.
package graph

import (
	"cmp"
	"errors"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS

// Filters returns the filters which are built in, by name, without their
// options, which Filter returns. Those which don't work with the version of
// FFmpeg are left out: "aselect" before 8.0.2, and "blackdetect_vulkan" before 9.
func Filters() []schema.Filter {
	var result []schema.Filter
	var opaque uintptr
	for {
		filter := ff.AVFilter_iterate(&opaque)
		if filter == nil {
			break
		} else if broken(filter.Name()) != "" {
			continue
		}
		result = append(result, newFilter(filter))
	}
	slices.SortFunc(result, func(a, b schema.Filter) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return result
}

// Filter returns a filter which is built in, with its options: its own, in
// the order they're given by position, then those of what it uses, such as
// FFmpeg's resampler, and those which every filter has. An option which can't
// be set, or which has the name of another that FFmpeg sets instead, is left
// out.
func Filter(name string) (*schema.Filter, error) {
	i, err := newInstance(name, name)
	if err != nil {
		return nil, err
	}
	defer i.close()

	result := newFilter(i.filter)
	for _, opt := range i.options {
		result.Options = append(result.Options, opt.schema())
	}
	return &result, nil
}

// NodeOptions returns each of the options a filter node may have, as Filter
// does, with the node's value, or the default. It's an error when the node
// has an option its filter doesn't, but the values aren't checked, which
// CheckNode does.
func NodeOptions(node schema.Node) ([]schema.NodeOption, error) {
	i, err := newNodeInstance(node)
	if err != nil {
		return nil, err
	}
	defer i.close()

	// The last value for an option is the one FFmpeg uses
	opts, err := i.resolve(node)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(opts))
	for _, opt := range opts {
		values[opt.Name] = opt.Value
	}

	result := make([]schema.NodeOption, 0, len(i.options))
	for _, opt := range i.options {
		o := schema.NodeOption{FilterOption: opt.schema()}
		if o.Value, o.Set = values[o.Name]; !o.Set {
			o.Value = o.Default
		}
		result = append(result, o)
	}
	return result, nil
}

// ResolveOptions returns a filter node's options, in order, with the filter's
// names for those which are given by position, or with an alias
func ResolveOptions(node schema.Node) ([]schema.Option, error) {
	i, err := newNodeInstance(node)
	if err != nil {
		return nil, err
	}
	defer i.close()
	return i.resolve(node)
}

// CheckNode returns the errors in a filter node: that its filter isn't built
// in, or for each option, that the filter doesn't have it, or its value can't
// be parsed or is out of range. An option which is text to FFmpeg, such as
// an expression, is only checked when the filter is initialized.
func CheckNode(node schema.Node) error {
	i, err := newNodeInstance(node)
	if err != nil {
		return err
	}
	defer i.close()

	opts, err := i.resolve(node)
	return errors.Join(err, i.set(node, opts))
}

// NodePads returns a filter node's input and output pads. When they depend on
// its options, as for "split" and "concat", the filter is initialized with
// them, which for a few filters does more: "movie" opens its file.
func NodePads(node schema.Node) (inputs, outputs []schema.FilterPad, err error) {
	i, err := newNodeInstance(node)
	if err != nil {
		return nil, nil, err
	}
	defer i.close()

	opts, err := i.resolve(node)
	if err := errors.Join(err, i.set(node, opts)); err != nil {
		return nil, nil, err
	}
	if i.filter.Flags()&(ff.AVFILTER_FLAG_DYNAMIC_INPUTS|ff.AVFILTER_FLAG_DYNAMIC_OUTPUTS) != 0 {
		if err := logged(func() error { return ff.AVFilterContext_init_dict(i.ctx, nil) }); err != nil {
			return nil, nil, gomedia.ErrBadParameter.Withf("%s: %s: %v", node.Name, node.Filter, err)
		}
	}
	return newPads(i.ctx.InputPads()), newPads(i.ctx.OutputPads()), nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

func newFilter(filter *ff.AVFilter) schema.Filter {
	flags := filter.Flags()
	return schema.Filter{
		Name:           filter.Name(),
		Description:    filter.Description(),
		Inputs:         newPads(filter.InputPads()),
		Outputs:        newPads(filter.OutputPads()),
		DynamicInputs:  flags.Is(ff.AVFILTER_FLAG_DYNAMIC_INPUTS),
		DynamicOutputs: flags.Is(ff.AVFILTER_FLAG_DYNAMIC_OUTPUTS),
		Timeline:       flags&ff.AVFILTER_FLAG_SUPPORT_TIMELINE != 0,
		Hardware:       flags.Is(ff.AVFILTER_FLAG_HWDEVICE),
	}
}

func newPads(pads []ff.AVFilterPad) []schema.FilterPad {
	var result []schema.FilterPad
	for _, pad := range pads {
		media := schema.MediaVideo
		if pad.Type == ff.AVMEDIA_TYPE_AUDIO {
			media = schema.MediaAudio
		}
		result = append(result, schema.FilterPad{Name: pad.Name, Type: media})
	}
	return result
}

// getFilter returns FFmpeg's filter with a name
func getFilter(name string) (*ff.AVFilter, error) {
	if filter := ff.AVFilter_get_by_name(name); filter == nil {
		return nil, gomedia.ErrNotFound.Withf("filter %q isn't built in", name)
	} else if version := broken(name); version != "" {
		return nil, gomedia.ErrNotFound.Withf("filter %q needs FFmpeg %s or later", name, version)
	} else {
		return filter, nil
	}
}

// broken returns the version of FFmpeg which a filter needs, when it doesn't
// work with this one, or an empty string
func broken(name string) string {
	version := ff.AVFilter_version()
	switch {
	case name == "blackdetect_vulkan" && version < 12<<16:
		// It reads its input when it's freed, so it crashes before it's linked
		return "9"
	case name == "aselect" && version < 11<<16|4<<8|102:
		// It passes on every frame
		return "8.0.2"
	default:
		return ""
	}
}
