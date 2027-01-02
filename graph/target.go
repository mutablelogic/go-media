package graph

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unsafe"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	types "github.com/mutablelogic/go-media/internal/types"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type targetOpts struct {
	profiles map[schema.MediaType]profile.Profile
	shortest bool
}

// TargetOpt is an option for a target
type TargetOpt func(*targetOpts) error

// encoding is the profile of a target's pad
type encoding struct {
	profile profile.Profile
	media   schema.MediaType
	writer  *writer.Writer
	open    bool             // What the profile doesn't set comes from the graph
	device  *hardware.Device // Whose frames its encoder is given, or nil for those in memory

	// When the profile's encoder is one of some
	choice
}

// choice is the encoders which are left to try for a target's pad, and why those before
// them couldn't be used
type choice struct {
	others []*profile.VideoProfile
	failed []error
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// rateTolerance is how much two frame rates which are the same may differ,
// as a proportion, so 29.97 is 30000/1001
const rateTolerance = 1e-4

////////////////////////////////////////////////////////////////////////////////
// OPTIONS

// WithProfile gives the codec, and any of its options, for each of a target's
// audio streams, or video streams, when its writer was made without them. The
// profile's an *AudioProfile or *VideoProfile, and what it doesn't set, such
// as the size, comes from what the graph produces.
//
// That includes the color space and range of video. Its color primaries and
// transfer are those of the source of its frames, which for a filter with more
// than one input, such as "overlay", is its main one. They aren't known after a
// filter which may change them, such as "zscale", or which combines sources which
// aren't the same, such as "hstack": set them in the profile. Frames are
// converted to a color space or range which the profile sets, but its primaries
// and transfer only say what they are.
func WithProfile(p profile.Profile) TargetOpt {
	return func(o *targetOpts) error {
		var media schema.MediaType
		switch v := p.(type) {
		case *profile.AudioProfile:
			media = schema.MediaAudio
			if v == nil || v.Codec() == nil {
				return gomedia.ErrBadParameter.With("the audio profile has no codec")
			}
		case *profile.VideoProfile:
			media = schema.MediaVideo
			if v == nil || v.Codec() == nil { // It has one when its encoder is still to choose
				return gomedia.ErrBadParameter.With("the video profile has no codec")
			}
		default:
			return gomedia.ErrBadParameter.Withf("a target's profile is audio or video, not %T", p)
		}
		if _, exists := o.profiles[media]; exists {
			return gomedia.ErrBadParameter.Withf("the target has more than one %s profile", media)
		}
		if o.profiles == nil {
			o.profiles = make(map[schema.MediaType]profile.Profile)
		}
		clone, err := cloneProfile(p)
		if err != nil {
			return err
		}
		o.profiles[media] = clone
		return nil
	}
}

// WithShortest ends a target when the first of its streams does, such as the sound
// of a recording when its picture ends. The others may be slightly longer.
// Without it, a target ends when they all have.
func WithShortest() TargetOpt {
	return func(o *targetOpts) error {
		o.shortest = true
		return nil
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// release frees the copies of the target's profiles
func (n *Node) release() {
	for _, p := range n.profiles {
		releaseProfile(p)
	}
	n.profiles = nil
}

// encoding returns the profile for a target's pad, which is nil for a frame
// target: the writer's, or when it was made without any, the target's, or one
// with the default codec of the writer's container
//
// When its encoder is chosen, it's from those of the choice, if there is one.
func (n *Node) encoding(pad schema.Pad, media schema.MediaType, from *choice) (*encoding, error) {
	if n.writer == nil {
		return nil, nil
	}
	if !n.open {
		index, _ := pad.Index()
		p := n.writer.Streams()[index]
		if codec := p.Codec(); codec == nil || !codec.IsEncoder {
			return nil, fmt.Errorf("%s input %s: the writer copies the stream, and doesn't encode it", media, pad.Pad)
		}
		return &encoding{profile: p, media: media}, nil
	}

	output := n.writer.Output()
	if output == nil || output.Context() == nil {
		return nil, errors.New("the writer has no output format")
	}
	e := &encoding{media: media, writer: n.writer, open: true}
	if p, exists := n.profiles[media]; exists {
		clone, err := cloneProfile(p)
		if err != nil {
			return nil, err
		}
		e.profile = clone
	} else {
		id := output.Context().AudioCodec()
		if media == schema.MediaVideo {
			id = output.Context().VideoCodec()
		}
		if id == ff.AV_CODEC_ID_NONE {
			return nil, fmt.Errorf("%s input %s: %s has no default %s codec: give the target a profile", media, pad.Pad, output.Format, media)
		}
		codec := ff.AVCodec_find_encoder(id)
		if codec == nil {
			return nil, fmt.Errorf("%s input %s: no encoder is built in for %s, %s's default %s codec: give the target a profile", media, pad.Pad, id.String(), output.Format, media)
		}
		var err error
		if media == schema.MediaVideo {
			e.profile, err = profile.NewVideoProfile(codec.Name())
		} else {
			e.profile, err = profile.NewAudioProfile(codec.Name())
		}
		if err != nil {
			return nil, err
		}
	}

	// Whether the container has the codec, when it's known
	if ff.AVFormat_query_codec(output.Context(), e.profile.Par().CodecID(), ff.FF_COMPLIANCE_NORMAL) == 0 {
		e.release()
		return nil, fmt.Errorf("%s input %s: %s can't have %s", media, pad.Pad, output.Format, e.profile.Codec().Name)
	}
	if v, ok := e.profile.(*profile.VideoProfile); ok && v.Chooses() {
		if err := e.choose(v, from); err != nil {
			e.release()
			return nil, fmt.Errorf("%s input %s: %w", media, pad.Pad, err)
		}
	}
	return e, nil
}

// choose sets the profile to that of the first of its encoders which opens, as the format
// of the graph's frames depends on it, and keeps the rest for if it doesn't take their size
func (e *encoding) choose(p *profile.VideoProfile, from *choice) error {
	if from == nil {
		profiles, err := e.writer.Encoders(p)
		if err != nil {
			return err
		}
		from = &choice{others: profiles}
	}
	failed := slices.Clone(from.failed)
	for i, p := range from.others {
		var chosen *profile.VideoProfile
		err := tried(func() (err error) {
			chosen, err = e.try(p)
			return err
		})
		if errors.Is(err, gomedia.ErrBadParameter) {
			return fmt.Errorf("%s: %w", p.Name, err)
		} else if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", p.Name, err))
			continue
		}
		if p, err = p.Clone(); err != nil { // As the graph sets what it doesn't have
			return err
		}
		p.Device = chosen.Device
		e.profile, e.choice = p, choice{others: from.others[i+1:], failed: failed}
		return nil
	}
	return errors.Join(failed...)
}

// try opens a profile's encoder, with a size and frame rate when it has none, and
// returns the profile it was opened with
func (e *encoding) try(p *profile.VideoProfile) (*profile.VideoProfile, error) {
	try, err := p.Clone()
	if err != nil {
		return nil, err
	}
	var options []any
	if p.Width == nil {
		options = append(options, profile.OptionWidth, 256)
	}
	if p.Height == nil {
		options = append(options, profile.OptionHeight, 256)
	}
	if p.FrameRate == nil {
		rate := 25.0
		if rates := p.Codec().Context().SupportedFramerates(); len(rates) > 0 {
			rate = ff.AVUtil_rational_q2d(rates[0])
		}
		options = append(options, profile.OptionFrameRate, rate)
	}
	if formats := p.Codec().Context().PixelFormats(); p.PixelFormat == nil {
		if i := slices.IndexFunc(formats, func(f ff.AVPixelFormat) bool { return !ff.AVUtil_pix_fmt_is_hwaccel(f) }); i >= 0 {
			options = append(options, profile.OptionPixelFormat, ff.AVUtil_get_pix_fmt_name(formats[i]))
		}
	}
	for i := 0; i < len(options); i += 2 {
		if err := try.Set(options[i].(string), options[i+1]); err != nil {
			return nil, err
		}
	}
	chosen, err := e.writer.TryEncoder(try)
	if err != nil {
		return nil, err
	}
	return chosen.(*profile.VideoProfile), nil
}

func (e *encoding) codec() *ff.AVCodec {
	return e.profile.Codec().Context()
}

// limit sets the formats a buffer sink takes, so that FFmpeg converts to
// them: the profile's, or those which its encoder takes. A color space or
// range which the profile sets is converted to as well. Its size, frame rate,
// sample rate and channel layout aren't converted when the profile sets them.
func (e *encoding) limit(sink *ff.AVFilterContext) error {
	obj, par, codec := unsafe.Pointer(sink), e.profile.Par(), e.codec()
	if e.device != nil {
		return ff.AVUtil_opt_set_array_pixel_fmt(obj, "pixel_formats", []ff.AVPixelFormat{e.device.Encoder(codec)}, ff.AV_OPT_SEARCH_CHILDREN)
	}
	if e.media == schema.MediaVideo {
		formats := []ff.AVPixelFormat{par.PixelFormat()}
		if v, ok := e.profile.(*profile.VideoProfile); e.open && ok && v.PixelFormat == nil {
			// Frames are in memory, and the writer copies them to a device for an encoder
			// which takes those
			var err error
			if formats, err = e.writer.PixelFormats(v); err != nil {
				return err
			}
		}
		if space := par.ColorSpace(); space != ff.AVCOL_SPC_UNSPECIFIED {
			if err := ff.AVUtil_opt_set_array_int(obj, "colorspaces", []int{int(space)}, ff.AV_OPT_SEARCH_CHILDREN); err != nil {
				return err
			}
		}
		if r := par.ColorRange(); r != ff.AVCOL_RANGE_UNSPECIFIED {
			if err := ff.AVUtil_opt_set_array_int(obj, "colorranges", []int{int(r)}, ff.AV_OPT_SEARCH_CHILDREN); err != nil {
				return err
			}
		}
		if len(formats) == 0 {
			return nil
		}
		return ff.AVUtil_opt_set_array_pixel_fmt(obj, "pixel_formats", formats, ff.AV_OPT_SEARCH_CHILDREN)
	}

	formats := []ff.AVSampleFormat{par.SampleFormat()}
	if a, ok := e.profile.(*profile.AudioProfile); e.open && ok {
		if a.SampleFormat == nil {
			formats = codec.SampleFormats()
		}
		if rates := codec.SupportedSamplerates(); a.SampleRate == nil && len(rates) > 0 {
			if err := ff.AVUtil_opt_set_array_int(obj, "samplerates", rates, ff.AV_OPT_SEARCH_CHILDREN); err != nil {
				return err
			}
		}
		if layouts := codec.ChannelLayouts(); a.ChannelLayout == nil && len(layouts) > 0 {
			if err := ff.AVUtil_opt_set_array_channel_layout(obj, "channel_layouts", layouts, ff.AV_OPT_SEARCH_CHILDREN); err != nil {
				return err
			}
		}
	}
	if len(formats) == 0 {
		return nil
	}
	return ff.AVUtil_opt_set_array_sample_fmt(obj, "sample_formats", formats, ff.AV_OPT_SEARCH_CHILDREN)
}

// complete sets what the profile doesn't, from a buffer sink which is
// configured
func (e *encoding) complete(sink *ff.AVFilterContext) error {
	if !e.open {
		return nil
	}
	switch p := e.profile.(type) {
	case *profile.VideoProfile:
		return e.completeVideo(p, sink)
	case *profile.AudioProfile:
		if p.SampleRate == nil {
			if err := p.Set(profile.OptionSampleRate, uint64(ff.AVBufferSink_get_sample_rate(sink))); err != nil {
				return err
			}
		}
		if p.SampleFormat == nil {
			if err := p.Set(profile.OptionSampleFormat, ff.AVUtil_get_sample_fmt_name(sink.InputLink(0).SampleFormat())); err != nil {
				return err
			}
		}
		if p.ChannelLayout == nil {
			layout := ff.AVBufferSink_get_ch_layout(sink)
			defer ff.AVUtil_channel_layout_uninit(&layout)
			name, err := ff.AVUtil_channel_layout_describe(&layout)
			if err != nil {
				return err
			}
			return p.Set(profile.OptionChannelLayout, name)
		}
	}
	return nil
}

func (e *encoding) completeVideo(p *profile.VideoProfile, sink *ff.AVFilterContext) error {
	if p.FrameRate == nil {
		rate, ok := frameRate(ff.AVBufferSink_get_frame_rate(sink))
		if !ok {
			return errors.New(`the frame rate isn't known: add a "fps" filter`)
		}

		// An encoder may only have some rates
		if rates := e.codec().SupportedFramerates(); len(rates) > 0 {
			names := make([]string, 0, len(rates))
			index := slices.IndexFunc(rates, func(r ff.AVRational) bool {
				names = append(names, rational(r))
				return sameRate(rate, ff.AVUtil_rational_q2d(r))
			})
			if index < 0 {
				return fmt.Errorf(`%s doesn't encode %.5g frames a second: add a "fps" filter, for one of %s`, p.Name, rate, strings.Join(names, ", "))
			}
			rate = ff.AVUtil_rational_q2d(rates[index])
		}
		if err := p.Set(profile.OptionFrameRate, rate); err != nil {
			return err
		}
	}
	if p.Width == nil {
		if err := p.Set(profile.OptionWidth, uint64(ff.AVBufferSink_get_w(sink))); err != nil {
			return err
		}
	}
	if p.Height == nil {
		if err := p.Set(profile.OptionHeight, uint64(ff.AVBufferSink_get_h(sink))); err != nil {
			return err
		}
	}
	if p.PixelFormat == nil {
		if err := p.Set(profile.OptionPixelFormat, ff.AVUtil_get_pix_fmt_name(softwareFormat(sink.InputLink(0)))); err != nil {
			return err
		}
	}
	if sar := rational(ff.AVBufferSink_get_sample_aspect_ratio(sink)); p.SampleAspectRatio == nil && sar != "" {
		return p.Set(profile.OptionSampleAspectRatio, sar)
	}
	return nil
}

// check returns what the profile has which the graph doesn't produce, and
// isn't converted
func (e *encoding) check(sink *ff.AVFilterContext) []error {
	var result []error
	add := func(got, want any, filter string) {
		result = append(result, fmt.Errorf("the graph produces %v, and the profile is %v: add %s", got, want, filter))
	}
	par := e.profile.Par()
	if e.media == schema.MediaVideo {
		if w, h := ff.AVBufferSink_get_w(sink), ff.AVBufferSink_get_h(sink); w != par.Width() || h != par.Height() {
			add(fmt.Sprintf("%dx%d", w, h), fmt.Sprintf("%dx%d", par.Width(), par.Height()), `a "scale" filter`)
		}
		if tb := e.profile.TimeBase(); tb != nil {
			want := ff.AVUtil_rational_q2d(ff.AVUtil_rational_invert(*tb))
			text := fmt.Sprintf("%.5g frames a second", want)
			if got, ok := frameRate(ff.AVBufferSink_get_frame_rate(sink)); !ok {
				add("a frame rate which isn't known", text, `a "fps" filter`)
			} else if !sameRate(got, want) {
				add(fmt.Sprintf("%.5g frames a second", got), text, `a "fps" filter`)
			}
		}
		return result
	}
	if rate := ff.AVBufferSink_get_sample_rate(sink); rate != par.SampleRate() {
		add(fmt.Sprint(rate, " Hz"), fmt.Sprint(par.SampleRate(), " Hz"), `an "aresample" filter`)
	}
	got, want := ff.AVBufferSink_get_ch_layout(sink), par.ChannelLayout()
	defer ff.AVUtil_channel_layout_uninit(&got)
	if !ff.AVUtil_channel_layout_compare(&got, &want) {
		gotName, _ := ff.AVUtil_channel_layout_describe(&got)
		wantName, _ := ff.AVUtil_channel_layout_describe(&want)
		add(gotName, wantName, `an "aformat" filter`)
	}
	return result
}

// schema returns the profile, for a validation
func (e *encoding) schema(pad schema.Pad) schema.TargetProfile {
	par := e.profile.Par()
	p := schema.TargetProfile{
		Pad:     pad,
		Codec:   e.codec().Name(),
		Bitrate: par.BitRate(),
		Format:  schema.Format{Type: e.media},
	}
	if opts := e.profile.Options(); len(opts) > 0 && string(opts) != "{}" {
		p.Options = opts
	}
	tb := e.profile.TimeBase()
	if tb != nil {
		p.Format.TimeBase = rational(*tb)
	}
	if e.media == schema.MediaVideo {
		p.Format.Width, p.Format.Height = par.Width(), par.Height()
		p.Format.PixelFormat = ff.AVUtil_get_pix_fmt_name(par.PixelFormat())
		p.Format.SampleAspectRatio = rational(par.SampleAspectRatio())
		if v := par.ColorSpace(); v != ff.AVCOL_SPC_UNSPECIFIED {
			p.Format.ColorSpace = ff.AVUtil_color_space_name(v)
		}
		if v := par.ColorRange(); v != ff.AVCOL_RANGE_UNSPECIFIED {
			p.Format.ColorRange = ff.AVUtil_color_range_name(v)
		}
		if v := par.ColorPrimaries(); v != ff.AVCOL_PRI_UNSPECIFIED {
			p.Format.ColorPrimaries = ff.AVUtil_color_primaries_name(v)
		}
		if v := par.ColorTransfer(); v != ff.AVCOL_TRC_UNSPECIFIED {
			p.Format.ColorTransfer = ff.AVUtil_color_transfer_name(v)
		}
		if v := par.ChromaLocation(); v != ff.AVCHROMA_LOC_UNSPECIFIED {
			p.Format.ChromaLocation = ff.AVUtil_chroma_location_name(v)
		}
		if v, ok := e.profile.(*profile.VideoProfile); ok {
			p.Hardware, p.Device = v.Hardware, v.Device
			if e.device != nil {
				p.Hardware, p.Device = e.device.Type().String(), e.device.Info().Device
			}
			p.Format.MasteringDisplay = types.Value(v.MasteringDisplay)
			p.Format.ContentLight = types.Value(v.ContentLight)
		}
		if tb != nil {
			p.Format.FrameRate = rational(ff.AVUtil_rational_invert(*tb))
		}
		return p
	}
	p.Format.SampleRate = par.SampleRate()
	p.Format.SampleFormat = ff.AVUtil_get_sample_fmt_name(par.SampleFormat())
	layout := par.ChannelLayout()
	p.Format.ChannelLayout, _ = ff.AVUtil_channel_layout_describe(&layout)
	return p
}

// tryOpen opens the profile's encoder, and closes it, as an encoder may not
// take what the profile has, such as a size which is odd. A writer which was
// made with its streams has opened theirs.
func (e *encoding) tryOpen() error {
	if !e.open {
		return nil
	}
	return e.writer.CheckEncoder(e.profile)
}

// release frees what a profile which came from the graph holds, which isn't
// used after it. A writer which is opened with the profile keeps it instead.
func (e *encoding) release() {
	if e.open {
		releaseProfile(e.profile)
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// cloneProfile returns a copy of an audio or video profile, which can be set
// without changing the other
func cloneProfile(p profile.Profile) (profile.Profile, error) {
	switch p := p.(type) {
	case *profile.AudioProfile:
		return p.Clone()
	case *profile.VideoProfile:
		return p.Clone()
	}
	return p, nil
}

// usesDevice returns whether a writer can be given a device for a video profile, which is
// unless its encoder is for another type
func usesDevice(p profile.Profile, device *hardware.Device) bool {
	v, ok := p.(*profile.VideoProfile)
	if !ok || v.Chooses() {
		return true
	}
	codec := v.Codec().Context()
	return device.Encoder(codec) != ff.AV_PIX_FMT_NONE || len(hardware.CodecTypes(codec)) == 0
}

// releaseProfile frees what a copy of a profile holds
func releaseProfile(p profile.Profile) {
	if p, ok := p.(*profile.AudioProfile); ok {
		p.Release()
	}
}

func frameRate(rate ff.AVRational) (float64, bool) {
	if rate.Num() <= 0 || rate.Den() <= 0 {
		return 0, false
	}
	return ff.AVUtil_rational_q2d(rate), true
}

func sameRate(a, b float64) bool {
	return math.Abs(a-b) <= rateTolerance*max(a, b)
}
