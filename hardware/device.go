// Package hardware finds the GPUs and other devices which FFmpeg can decode, filter
// and encode with, and what each can do
package hardware

import (
	"errors"
	"fmt"
	"iter"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Info describes a device
type Info struct {
	Type        Type   `json:"type"`                  // How it's used
	Device      string `json:"device,omitempty"`      // What Open takes, such as "/dev/dri/renderD128" or a GPU's index, or empty for the default
	Description string `json:"description,omitempty"` // The GPU's name or its driver, when FFmpeg says
	Software    bool   `json:"software,omitempty"`    // Whether it's a driver which uses the CPU instead of a GPU
}

// Device is an open device. It's safe to use from more than one goroutine.
type Device struct {
	info Info

	mu  sync.Mutex
	ref *ff.AVBufferRef

	once   sync.Once
	codecs []Codec // What Codecs found
}

// Opt is an option for Open
type Opt func(*opts) error

type opts struct {
	options [][2]string
}

// FramesOpt is an option for FramesContext
type FramesOpt func(*framesOpts)

type framesOpts struct {
	color ff.AVColorRange
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// maxIndex is the most devices of a type which are looked for
	maxIndex = 16

	// testSize is the width and height of the frames which are used to test a device,
	// which is that of the samples. Some can't encode or decode smaller ones.
	testSize = 256

	// testFrameCount is how many there are, as some types need a fixed number
	testFrameCount = 4
)

// errFrames is when a device opens, but has no frames
var errFrames = errors.New("can't make frames")

// errMissing is when Direct3D opens its default device, for an index there isn't
var errMissing = errors.New("there's no device with that index")

// What FFmpeg logs when it opens a device
var (
	reVulkan = regexp.MustCompile(`^Device \d+ selected: (.+) \(([a-z]+)\) \(0x[0-9a-f]+\)$`)
	reVAAPI  = regexp.MustCompile(`^VAAPI driver: (.+)\.$`)
	reD3D    = regexp.MustCompile(`^Using device ([0-9a-f]{4}:[0-9a-f]{4}) \((.*)\)\.$`)
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// WithOption sets one of the options FFmpeg has for a type of device, such as "driver"
// for VAAPI
func WithOption(key, value string) Opt {
	return func(o *opts) error {
		if key == "" {
			return gomedia.ErrBadParameter.With("an option needs a name")
		}
		o.options = append(o.options, [2]string{key, value})
		return nil
	}
}

// WithColorRange sets the color range of the frames' pixels, which is limited without it.
// It's only needed for VideoToolbox, whose frames all have the same one.
func WithColorRange(color ff.AVColorRange) FramesOpt {
	return func(o *framesOpts) {
		o.color = color
	}
}

// Open opens a device, which is such as "/dev/dri/renderD128" or a GPU's index, or the
// default of its type when it's empty. The error is ErrNotImplemented when FFmpeg isn't
// built with the type, and ErrNotFound when there's no such device, or it can't be used,
// such as in a container which wasn't given one.
func Open(t Type, device string, opt ...Opt) (*Device, error) {
	var o opts
	for _, fn := range opt {
		if err := fn(&o); err != nil {
			return nil, err
		}
	}
	if !slices.Contains(Types(), t) {
		return nil, gomedia.ErrNotImplemented.Withf("FFmpeg isn't built with %v devices", t)
	}

	var dict *ff.AVDictionary
	if len(o.options) > 0 {
		dict = ff.AVUtil_dict_alloc()
		defer ff.AVUtil_dict_free(dict)
		for _, kv := range o.options {
			if err := ff.AVUtil_dict_set(dict, kv[0], kv[1], 0); err != nil {
				return nil, err
			}
		}
	}

	// FFmpeg only says why it can't, and which device it is, in what it logs
	d := &Device{info: Info{Type: t, Device: device}}
	var err error
	lines := ff.AVUtil_log_capture_only(ff.AV_LOG_VERBOSE, func() {
		if d.ref, err = ff.AVUtil_hwdevice_ctx_create(ff.AVHWDeviceType(t), device, dict); err == nil {
			err = testFrames(d.ref)
		}
	})
	d.info.Description, d.info.Software = describe(lines)
	if d.ref != nil && missing(d.info) {
		err = errMissing
	}
	if err != nil {
		d.Close()
		return nil, openError(d.info, err, lines)
	}
	return d, nil
}

// Preferred returns the types which Default tries, in order: those for video on this
// platform, which FFmpeg is built with
func Preferred() []Type {
	return defaults()
}

// Default opens the first device which can be used, in the order of Types, or of the types
// which are given. It isn't one which uses the CPU, as software is faster without it, nor by
// default of a type which is only for other things than video. The error is ErrNotFound when there's none, and says why for
// each type.
func Default(types ...Type) (*Device, error) {
	if len(types) == 0 {
		types = defaults()
	}
	return first(types, Open)
}

// DefaultDecoder is Default for a device of a type which FFmpeg can decode a codec with.
// The device itself may not be able to, or not every profile and size of it.
func DefaultDecoder(codec ff.AVCodecID) (*Device, error) {
	t := slices.DeleteFunc(defaults(), func(t Type) bool {
		decoder, _ := findDecoder(codec, t)
		return decoder == nil
	})
	if len(t) == 0 {
		return nil, gomedia.ErrNotFound.Withf("FFmpeg isn't built with any type of device which decodes %v", codec.Name())
	}
	return first(t, Open)
}

// Close releases the device. Any decoder, filter, encoder or frame which uses it keeps
// it open until it's closed too.
func (d *Device) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	ff.AVUtil_buffer_unref(d.ref)
	d.ref = nil
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (i Info) String() string {
	return types.Stringify(i)
}

func (d *Device) String() string {
	return d.info.String()
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Info returns the device's type, name and description
func (d *Device) Info() Info {
	return d.info
}

// Type returns the device's type
func (d *Device) Type() Type {
	return d.info.Type
}

// Context returns a new reference to FFmpeg's device, for the bindings, or nil once it's
// closed. It keeps the device open until the caller releases it with AVUtil_buffer_unref,
// which can be as soon as something else has its own, such as from SetHWDeviceContext.
func (d *Device) Context() *ff.AVBufferRef {
	d.mu.Lock()
	defer d.mu.Unlock()
	return ff.AVUtil_buffer_ref(d.ref)
}

// Formats returns the pixel formats in memory which there can be frames of on the device,
// or nil when it's closed, or FFmpeg doesn't say. An encoder may not take them all.
func (d *Device) Formats() []ff.AVPixelFormat {
	ref := d.Context()
	if ref == nil {
		return nil
	}
	defer ff.AVUtil_buffer_unref(ref)
	constraints := ff.AVUtil_hwdevice_get_hwframe_constraints(ref)
	if constraints == nil {
		return nil
	}
	defer ff.AVUtil_hwframe_constraints_free(constraints)
	return slices.Clone(constraints.SoftwareFormats())
}

// FramesContext returns a pool of frames on the device, whose pixels have a format, such
// as AV_PIX_FMT_NV12, and a size. The caller releases it with AVUtil_buffer_unref, and
// any frame from it keeps it, and the device, until it's closed. The number of frames is
// how many there are to start with, which for QSV, and some others, is the most which can
// be used at once. The error is ErrNotImplemented when the device has no such frames, rather
// than for something which may pass, such as having no memory left.
func (d *Device) FramesContext(format ff.AVPixelFormat, width, height, frames int, opts ...FramesOpt) (*ff.AVBufferRef, error) {
	var o framesOpts
	for _, opt := range opts {
		opt(&o)
	}
	if width <= 0 || height <= 0 || frames < 0 {
		return nil, gomedia.ErrBadParameter.Withf("invalid size %dx%d, for %d frames", width, height, frames)
	}
	ref := d.Context()
	if ref == nil {
		return nil, gomedia.ErrBadParameter.With("the device is closed")
	}
	defer ff.AVUtil_buffer_unref(ref)

	constraints := ff.AVUtil_hwdevice_get_hwframe_constraints(ref)
	if constraints == nil || len(constraints.Formats()) == 0 {
		ff.AVUtil_hwframe_constraints_free(constraints)
		return nil, gomedia.ErrNotImplemented.Withf("FFmpeg can't make frames for %v", d.info.Type)
	}
	defer ff.AVUtil_hwframe_constraints_free(constraints)
	if formats := constraints.SoftwareFormats(); len(formats) > 0 && !slices.Contains(formats, format) {
		return nil, gomedia.ErrNotImplemented.Withf("%v has no frames of %v, only %v", d.info.Type, format, formats)
	}
	pool, err := newPool(ref, constraints.Formats()[0], format, o.color, width, height, frames)
	if err != nil {
		return nil, fmt.Errorf("%w: %v can't make %dx%d frames of %v: %w", framesError(err), d.info.Type, width, height, format, err)
	}
	return pool, nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS

// Devices returns the devices which can be used, in the order of Types. It opens each to
// find out, so it can take a second or more. A GPU is there once for each type it has.
func Devices() []Info {
	return list(Types(), Open)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// defaults returns the types which Default tries
func defaults() []Type {
	built := Types()
	return slices.DeleteFunc(preferred(runtime.GOOS), func(t Type) bool {
		return !slices.Contains(built, t)
	})
}

// openFunc is Open, or what a test has in place of it
type openFunc func(Type, string, ...Opt) (*Device, error)

// first returns the first device of some types which can be used and isn't software
func first(t []Type, open openFunc) (*Device, error) {
	var reasons []string
	for _, t := range t {
		// The first reason is the best, as most of the others are for an index which there isn't
		var reason string
		for device, err := range openEach(t, open) {
			var why string
			if err != nil {
				why = strings.TrimPrefix(err.Error(), gomedia.ErrNotFound.Error()+": ")
			} else if device.info.Software {
				why = fmt.Sprintf("%v only has %v, which uses the CPU", t, device.info.Description)
				device.Close()
			} else {
				return device, nil
			}
			if reason == "" {
				reason = why
			}
		}
		reasons = append(reasons, reason)
	}
	if len(reasons) == 0 {
		return nil, gomedia.ErrNotFound.With("FFmpeg isn't built with any type of device for this platform")
	}
	return nil, gomedia.ErrNotFound.With(strings.Join(reasons, "; "))
}

// list returns the devices of some types which can be used
func list(t []Type, open openFunc) []Info {
	var result []Info
	for _, t := range t {
		for device, err := range openEach(t, open) {
			if err == nil {
				result = append(result, device.Info())
				device.Close()
			}
		}
	}
	return result
}

// openEach opens each device a type may have, or returns why it can't. One which can't be
// used may be before one which can, so it tries them all.
func openEach(t Type, open openFunc) iter.Seq2[*Device, error] {
	return func(yield func(*Device, error) bool) {
		for _, name := range candidates(t) {
			device, err := open(t, name)
			if errors.Is(err, errMissing) {
				return
			}
			if !yield(device, err) {
				return
			}
		}
	}
}

// indexed returns whether devices of a type are numbered from zero
func indexed(t Type) bool {
	switch t {
	case CUDA, Vulkan, D3D11VA, D3D12VA:
		return true
	}
	return false
}

// candidates returns what the devices of a type may be called
func candidates(t Type) []string {
	switch {
	case indexed(t):
		result := make([]string, maxIndex)
		for i := range result {
			result[i] = strconv.Itoa(i)
		}
		return result
	case t == VAAPI && runtime.GOOS != "windows":
		// Glob only fails for a bad pattern
		if result, _ := filepath.Glob("/dev/dri/renderD*"); len(result) > 0 {
			return result
		}
	}
	return []string{""}
}

// missing returns whether a device is Direct3D's default one, which FFmpeg opens when
// there's none with an index, and doesn't describe
func missing(info Info) bool {
	return (info.Type == D3D11VA || info.Type == D3D12VA) && info.Device != "" && info.Device != "0" && info.Description == ""
}

// testFrames makes a frame on a device. Some devices open, but can't, such as Vulkan on
// a Raspberry Pi. It doesn't test a type which FFmpeg has no constraints for, such as
// DXVA2, as there's no knowing which frames it should make.
func testFrames(device *ff.AVBufferRef) error {
	constraints := ff.AVUtil_hwdevice_get_hwframe_constraints(device)
	if constraints == nil {
		return nil
	}
	defer ff.AVUtil_hwframe_constraints_free(constraints)
	if len(constraints.Formats()) == 0 {
		return errFrames
	}
	format := ff.AV_PIX_FMT_NV12
	if formats := constraints.SoftwareFormats(); len(formats) > 0 && !slices.Contains(formats, format) {
		format = formats[0]
	}

	pool, err := newPool(device, constraints.Formats()[0], format, ff.AVCOL_RANGE_UNSPECIFIED, testSize, testSize, testFrameCount)
	if err != nil {
		return fmt.Errorf("%w: %w", errFrames, err)
	}
	defer ff.AVUtil_buffer_unref(pool)
	frame := ff.AVUtil_frame_alloc()
	if frame == nil {
		return gomedia.ErrInternalError.With("no memory for a frame")
	}
	defer ff.AVUtil_frame_free(frame)
	if err := ff.AVUtil_hwframe_get_buffer(pool, frame); err != nil {
		return fmt.Errorf("%w: %w", errFrames, err)
	}
	return nil
}

// newPool returns a pool of frames of a size
func newPool(device *ff.AVBufferRef, format, software ff.AVPixelFormat, color ff.AVColorRange, width, height, frames int) (*ff.AVBufferRef, error) {
	pool := ff.AVUtil_hwframe_ctx_alloc(device)
	if pool == nil {
		return nil, gomedia.ErrInternalError.With("no memory for frames")
	}
	ctx := ff.AVUtil_hwframe_ctx(pool)
	ctx.SetFormat(format)
	ctx.SetSoftwareFormat(software)
	ctx.SetSize(width, height)
	ctx.SetInitialPoolSize(frames)
	if err := errors.Join(ctx.SetColorRange(color), ff.AVUtil_hwframe_ctx_init(pool)); err != nil {
		ff.AVUtil_buffer_unref(pool)
		return nil, err
	}
	return pool, nil
}

// framesError returns what kind of error FFmpeg's is, when it can't make frames:
// ErrNotImplemented for those which the device never has
func framesError(err error) error {
	var code ff.AVError
	if errors.As(err, &code) && (code.IsENOSYS() || code.IsEINVAL()) {
		return gomedia.ErrNotImplemented
	}
	return gomedia.ErrInternalError
}

// openError returns why a device can't be used, from what FFmpeg logged, as its own error
// can be misleading: it's "Operation not permitted" when there's no libcuda. VAAPI's
// reasons aren't logged as errors, and are the last lines but for what came of them.
func openError(info Info, err error, lines []ff.AVLogLine) error {
	name := info.Type.String()
	if info.Device != "" {
		name += " " + strconv.Quote(info.Device)
	}
	if errors.Is(err, errMissing) {
		return fmt.Errorf("%w: no %s device: %w", gomedia.ErrNotFound, name, err)
	}
	var reasons, others []string
	for _, line := range lines {
		text := strings.TrimSuffix(strings.TrimSpace(line.Message), ".")
		if text == "" {
			continue
		} else if line.Level > ff.AV_LOG_ERROR {
			others = append(others, text)
		} else if !slices.Contains(reasons, text) {
			reasons = append(reasons, text)
		}
	}
	if len(reasons) == 0 && !errors.Is(err, errFrames) {
		reasons = others[max(0, len(others)-2):]
	}
	if len(reasons) == 0 {
		return fmt.Errorf("%w: no %s device: %w", gomedia.ErrNotFound, name, err)
	}
	reason := strings.Join(reasons, ", ")
	if errors.Is(err, errFrames) {
		return fmt.Errorf("%w: no %s device: %w: %s", gomedia.ErrNotFound, name, errFrames, reason)
	}
	return fmt.Errorf("%w: no %s device: %s", gomedia.ErrNotFound, name, reason)
}

// describe returns a device's description, and whether it uses the CPU, from what FFmpeg
// logged when it opened
func describe(lines []ff.AVLogLine) (string, bool) {
	for _, line := range lines {
		text := strings.TrimSpace(line.Message)
		if m := reVulkan.FindStringSubmatch(text); m != nil {
			return m[1], m[2] == "software"
		} else if m := reVAAPI.FindStringSubmatch(text); m != nil {
			return m[1], false
		} else if m := reD3D.FindStringSubmatch(text); m != nil {
			return m[2], m[1] == "1414:008c" // Microsoft Basic Render Driver
		}
	}
	return "", false
}
