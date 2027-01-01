package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// Values of OptionHardware, which can also be a type of device, such as "vaapi"
const (
	HardwareNone     = "none"     // Encode in software
	HardwareAuto     = "auto"     // Encode on a device if one can, or in software
	HardwareRequired = "required" // Encode on a device, or it's an error
)

// sameFormats are pixel formats with the same samples in another order. Devices mostly
// have the second of each, and software the first.
var sameFormats = [][2]string{{"yuv420p", "nv12"}, {"yuv420p10le", "p010le"}}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Chooses returns whether the encoder is chosen when the profile is used, from those of
// Encoders, as its codec is a family such as "h264", or it says whether to use hardware
func (r *VideoProfile) Chooses() bool {
	return r.family != ff.AV_CODEC_ID_NONE || r.Hardware != "" || r.Device != ""
}

// Encoders returns a profile for each encoder which may be used, in the order to try
// them: those for a device, and then software. Each has the name of its encoder, the type
// of its device, and the options which are for it. A device isn't opened to find out if
// it's there. Types of device which are given are before others.
//
// It's only the profile itself when it doesn't choose. The error is ErrNotFound when
// FFmpeg isn't built with any.
func (r *VideoProfile) Encoders(first ...hardware.Type) ([]*VideoProfile, error) {
	if !r.Chooses() {
		return []*VideoProfile{r}, nil
	}
	shared, groups, err := r.groups()
	if err != nil {
		return nil, err
	}

	// A hardware encoder is the only one tried, before software
	named := r.codec != nil && isHardware(r.codec)
	var types []hardware.Type
	want := r.Hardware
	if want == "" && named {
		want = HardwareRequired
	}
	software := want == "" || want == HardwareNone || want == HardwareAuto
	switch want {
	case "", HardwareNone:
		if r.Device != "" {
			return nil, gomedia.ErrBadParameter.Withf("the device %q isn't used, as hardware isn't", r.Device)
		} else if named {
			return nil, gomedia.ErrBadParameter.Withf("%s is a hardware encoder, and the profile's hardware is %q", r.Name, want)
		}
	case HardwareAuto, HardwareRequired:
		types = hardware.Preferred()
	default:
		var t hardware.Type
		if err := t.UnmarshalText([]byte(want)); err != nil {
			return nil, err
		}
		types = []hardware.Type{t}
	}
	slices.SortStableFunc(types, func(a, b hardware.Type) int {
		rank := func(t hardware.Type) int {
			if i := slices.Index(first, t); i >= 0 {
				return i
			}
			return len(first)
		}
		return rank(a) - rank(b)
	})

	var result []*VideoProfile
	var failed []error
	add := func(codec *ff.AVCodec, hw string) {
		p, err := r.with(codec, hw, shared, groups[codec.Name()])
		if err != nil {
			failed = append(failed, err)
			return
		}
		result = append(result, p)
	}
	for _, t := range types {
		for _, codec := range hardware.Encoders(r.id(), t) {
			if !named || codec.Name() == r.Name {
				add(codec, t.String())
			}
		}
	}
	if software {
		if codec := r.software(named); codec != nil {
			add(codec, HardwareNone)
		}
	}
	if len(result) == 0 {
		if len(failed) > 0 {
			return nil, errors.Join(failed...)
		}
		return nil, gomedia.ErrNotFound.Withf("FFmpeg isn't built with an encoder for %s, whose hardware is %q", r.Name, want)
	}
	return result, nil
}

// Complete sets what the profile doesn't, such as the size, from another one's. An encoder
// can have a pixel format in place of the other's, with the same samples.
func (r *VideoProfile) Complete(from *VideoProfile) error {
	meta := r.ProfileMetaVideo
	err := r.complete(from)
	if err != nil {
		r.ProfileMetaVideo = meta
		return errors.Join(err, r.setPar())
	}
	return nil
}

// SetFor sets an option of one of the encoders which may be chosen, such as the "preset"
// of "h264_nvenc", or removes it when the value is nil. An encoder which FFmpeg isn't
// built with can have any, so that the profile can be used elsewhere.
func (r *VideoProfile) SetFor(encoder, name string, value any) error {
	if !r.Chooses() {
		return gomedia.ErrBadParameter.Withf("the encoder is always %q: use Set", r.Name)
	}
	if codec := ff.AVCodec_find_encoder_by_name(encoder); codec != nil {
		if codec.ID() != r.id() {
			return gomedia.ErrBadParameter.Withf("%s encodes %s, not %s", encoder, codec.ID().Name(), r.id().Name())
		}
		opt, exists := optionsForCodec(codec)[name]
		if _, shared := familyOptions()[name]; !exists || shared {
			return gomedia.ErrBadParameter.Withf("%q isn't an option of %q only", name, encoder)
		} else if value != nil {
			var err error
			if value, err = opt.Validate(value); err != nil {
				return err
			}
		}
	}
	shared, groups, err := r.groups()
	if err != nil {
		return err
	}
	if value == nil {
		delete(groups[encoder], name)
	} else {
		if groups[encoder] == nil {
			groups[encoder] = make(map[string]any)
		}
		groups[encoder][name] = value
	}
	for encoder, group := range groups {
		if len(group) > 0 {
			shared[encoder] = group
		}
	}
	opts, err := json.Marshal(shared)
	if err != nil {
		return err
	}
	r.Opts = opts
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// id returns what's encoded
func (r *VideoProfileMeta) id() ff.AVCodecID {
	if r.codec != nil {
		return r.codec.ID()
	}
	return r.family
}

// software returns the encoder which is used without a device: the profile's, or the
// first for what it encodes, or nil
func (r *VideoProfileMeta) software(named bool) *ff.AVCodec {
	if r.codec != nil && !named {
		return r.codec
	}
	usable := func(codec *ff.AVCodec) bool {
		return codec != nil && codec.ID() == r.id() && codec.IsEncoder() && !isHardware(codec) && !codec.Capabilities().Is(ff.AV_CODEC_CAP_EXPERIMENTAL)
	}
	if codec := ff.AVCodec_find_encoder(r.id()); usable(codec) {
		return codec
	}
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if usable(codec) {
			return codec
		}
	}
	return nil
}

// groups returns the options which are for every encoder, and those for each of them. An
// option of only one encoder has to be the profile's own, when it has one.
func (r *VideoProfileMeta) groups() (map[string]any, map[string]map[string]any, error) {
	shared, groups := make(map[string]any), make(map[string]map[string]any)
	if len(r.Opts) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(r.Opts))
		decoder.UseNumber()
		if err := decoder.Decode(&shared); err != nil {
			return nil, nil, gomedia.ErrBadParameter.Withf("invalid options: %w", err)
		} else if shared == nil {
			shared = make(map[string]any)
		}
	}
	for name, value := range shared {
		group, ok := value.(map[string]any)
		if !ok {
			if _, exists := familyOptions()[name]; !exists && r.codec == nil {
				return nil, nil, gomedia.ErrBadParameter.Withf("option %q is for one encoder: put it in the options of that one, such as %q", name, r.Name+"_vaapi")
			}
			continue
		}
		if codec := ff.AVCodec_find_encoder_by_name(name); codec != nil && codec.ID() != r.id() {
			return nil, nil, gomedia.ErrBadParameter.Withf("options for %s, which encodes %s, not %s", name, codec.ID().Name(), r.id().Name())
		}
		groups[name] = group
		delete(shared, name)
	}
	return shared, groups, nil
}

// with returns the profile with one encoder, and the type of its device
func (r *VideoProfile) with(codec *ff.AVCodec, hw string, shared, group map[string]any) (*VideoProfile, error) {
	opts := make(map[string]any)
	for name, value := range shared {
		if _, exists := familyOptions()[name]; exists || codec == r.codec {
			opts[name] = value
		}
	}
	maps.Copy(opts, group)
	data, err := json.Marshal(opts)
	if err != nil {
		return nil, err
	}

	p, err := NewVideoProfile(codec.Name())
	if err != nil {
		return nil, err
	}
	p.ProfileMetaVideo = r.ProfileMetaVideo
	p.Profile, p.PixelFormat = nil, nil
	p.Hardware, p.Opts = hw, data
	if hw != HardwareNone {
		p.Device = r.Device
	}
	if err := p.setPar(); err != nil {
		return nil, err
	}

	// Encoders don't have the same of these
	if v := types.Value(r.Profile); v != "" {
		if err := p.Set(OptionVideoProfile, v); err != nil {
			return nil, gomedia.ErrBadParameter.Withf("%s: %w", codec.Name(), err)
		}
	}
	if v := types.Value(r.PixelFormat); v != "" {
		if err := p.setPixelFormat(v); err != nil {
			return nil, gomedia.ErrBadParameter.Withf("%s: %w", codec.Name(), err)
		}
	}
	return p, nil
}

func (r *VideoProfile) complete(from *VideoProfile) error {
	fill(&r.Width, from.Width)
	fill(&r.Height, from.Height)
	fill(&r.FrameRate, from.FrameRate)
	fill(&r.SampleAspectRatio, from.SampleAspectRatio)
	for _, name := range []string{OptionColorSpace, OptionColorRange, OptionColorPrimaries, OptionColorTransfer,
		OptionChromaLocation, OptionMasteringDisplay, OptionContentLight} {
		fill(r.Color.option(name), *from.Color.option(name))
	}
	if format := types.Value(from.PixelFormat); r.PixelFormat == nil && format != "" {
		return r.setPixelFormat(format)
	}
	return r.setPar()
}

// fill sets a value which isn't set
func fill[T any](to **T, from *T) {
	if *to == nil {
		*to = from
	}
}

// setPixelFormat sets a pixel format, or the one with the same samples when the encoder
// only has that
func (r *VideoProfileMeta) setPixelFormat(name string) error {
	err := r.Set(OptionPixelFormat, name)
	if err == nil {
		return nil
	}
	for _, same := range sameFormats {
		for i := range same {
			if same[i] == name && r.Set(OptionPixelFormat, same[1-i]) == nil {
				return nil
			}
		}
	}
	return err
}

// findFamily returns what a name such as "h264" is for
func findFamily(name string) ff.AVCodecID {
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if codec.Type() == ff.AVMEDIA_TYPE_VIDEO && codec.ID().Name() == name {
			return codec.ID()
		}
	}
	return ff.AV_CODEC_ID_NONE
}

// isHardware returns whether an encoder uses a device, whether or not it needs to be given
// one. Some which do don't say so, such as VideoToolbox's.
func isHardware(codec *ff.AVCodec) bool {
	caps := codec.Capabilities()
	if codec.IsEncoder() && ff.AVCodec_get_hw_config(codec, 0) != nil {
		return true
	}
	return caps.Is(ff.AV_CODEC_CAP_HARDWARE) || caps.Is(ff.AV_CODEC_CAP_HYBRID)
}

// familyOptions returns the options which mean the same to each encoder
func familyOptions() map[string]Option {
	result := make(map[string]Option)
	for _, opt := range append(videoOptions(nil), Option{Name: OptionVideoProfile, Description: "Codec profile.", Type: "string"}) {
		result[opt.Name] = opt
	}
	return result
}

// hardwareOptions returns the options for which device encodes, if any
func hardwareOptions() []Option {
	hw := Option{
		Name:        OptionHardware,
		Description: "Whether to encode on a device: none, auto, required, or a type of device.",
		Type:        "string",
	}
	device := Option{
		Name:        OptionDevice,
		Description: "Which device encodes, such as a GPU's index, or /dev/dri/renderD128.",
		Type:        "string",
	}
	return []Option{hw, device}
}

// validHardware returns an error when a value isn't one of OptionHardware's
func validHardware(value string) error {
	if slices.Contains([]string{"", HardwareNone, HardwareAuto, HardwareRequired}, value) {
		return nil
	}
	var t hardware.Type
	if err := t.UnmarshalText([]byte(value)); err != nil || t.String() != value {
		return gomedia.ErrBadParameter.Withf("hardware %q isn't %s, or a type of device", value, strings.Join([]string{HardwareNone, HardwareAuto, HardwareRequired}, ", "))
	}
	return nil
}
