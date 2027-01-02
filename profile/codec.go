package profile

import (
	"math"
	"slices"
	"strconv"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// CodecType is what a codec, a profile or a stream is for: Audio, Video or
// Subtitle, or another of FFmpeg's media types, such as data
type CodecType ff.AVMediaType

// CodecMeta identifies a codec - its name, human-readable description, and
// media type - independent of its encode/decode capability or options.
type CodecMeta struct {
	Name        string    `json:"name"`                  // Codec name, e.g. "aac", "libmp3lame", "copy", ...
	Description string    `json:"description,omitempty"` // Codec description
	Type        CodecType `json:"type"`                  // Codec type; "audio", "video", "subtitle"
}

type Codec struct {
	CodecMeta
	IsEncoder  bool            `json:"is_encoder"`            // Whether this codec can encode
	IsDecoder  bool            `json:"is_decoder"`            // Whether this codec can decode
	IsHardware bool            `json:"is_hardware,omitempty"` // Whether this codec is only for hardware, which "h264" isn't, as it's the decoder for software too
	Hardware   []hardware.Type `json:"hardware,omitempty"`    // The types of device which it can use, whether or not there's one here
	Opts       []Option        `json:"opts,omitempty"`        // Codec options
	ctx        *ff.AVCodec     `json:"-"`                     // Internal codec
}

type CodecListRequest struct {
	Type       *CodecType `json:"type,omitempty" enum:"audio,video,subtitle"` // Codec type to filter codecs by; "audio", "video", "subtitle"
	IsEncoder  *bool      `json:"is_encoder,omitempty"`                       // Filter by encoder capability; both encoders and decoders are returned if omitted
	IsDecoder  *bool      `json:"is_decoder,omitempty"`                       // Filter by decoder capability; both encoders and decoders are returned if omitted
	IsHardware *bool      `json:"is_hardware,omitempty"`                      // Filter by hardware acceleration; both hardware and software codecs are returned if omitted
}

type CodecList []*Codec

type CodecGetRequest struct {
	IsEncoder *bool `json:"is_encoder,omitempty"` // Prefer an encoder (true) or decoder (false); tries an encoder then a decoder if omitted
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	Audio    = CodecType(ff.AVMEDIA_TYPE_AUDIO)
	Video    = CodecType(ff.AVMEDIA_TYPE_VIDEO)
	Subtitle = CodecType(ff.AVMEDIA_TYPE_SUBTITLE)
)

// privateProfile is FFmpeg's name for the codec profile of an encoder which has it as an
// option of its own, which is OptionVideoProfile or OptionAudioProfile here
const privateProfile = "profile"

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewCodec(codec *ff.AVCodec) *Codec {
	if codec == nil {
		return nil
	}
	return &Codec{
		CodecMeta: CodecMeta{
			Name:        codec.Name(),
			Description: codec.LongName(),
			Type:        CodecType(codec.Type()),
		},
		IsEncoder:  codec.IsEncoder(),
		IsDecoder:  codec.IsDecoder(),
		IsHardware: isHardware(codec),
		Hardware:   hardware.CodecTypes(codec),
		Opts:       OptionsForCodec(codec),
		ctx:        codec,
	}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r Codec) String() string {
	return types.Stringify(r)
}

func (r CodecList) String() string {
	return types.Stringify(r)
}

func (r CodecType) String() string {
	switch ff.AVMediaType(r) {
	case ff.AVMEDIA_TYPE_AUDIO:
		return "audio"
	case ff.AVMEDIA_TYPE_VIDEO:
		return "video"
	case ff.AVMEDIA_TYPE_SUBTITLE:
		return "subtitle"
	case ff.AVMEDIA_TYPE_DATA:
		return "data"
	case ff.AVMEDIA_TYPE_ATTACHMENT:
		return "attachment"
	default:
		return "unknown"
	}
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

func (r Codec) Context() *ff.AVCodec {
	return r.ctx
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - MARSHALING

func (r *CodecType) UnmarshalText(data []byte) error {
	text := strings.ToLower(strings.TrimSpace(string(data)))
	if r == nil {
		return gomedia.ErrBadParameter.Withf("nil CodecType")
	}
	switch text {
	case "audio":
		*r = CodecType(ff.AVMEDIA_TYPE_AUDIO)
	case "video":
		*r = CodecType(ff.AVMEDIA_TYPE_VIDEO)
	case "subtitle":
		*r = CodecType(ff.AVMEDIA_TYPE_SUBTITLE)
	case "data":
		*r = CodecType(ff.AVMEDIA_TYPE_DATA)
	case "attachment":
		*r = CodecType(ff.AVMEDIA_TYPE_ATTACHMENT)
	default:
		*r = CodecType(ff.AVMEDIA_TYPE_UNKNOWN)
		return gomedia.ErrBadParameter.Withf("invalid codec type: %q", text)
	}
	return nil
}

func (r *CodecType) UnmarshalJSON(data []byte) error {
	text, err := strconv.Unquote(string(data))
	if err != nil {
		return err
	}
	return r.UnmarshalText([]byte(text))
}

func (r CodecType) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Quote(r.String())), nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS - LIST

// ListCodecs returns the codecs which are built in, and match the request: both
// encoders and decoders, unless it chooses which
func ListCodecs(req CodecListRequest) CodecList {
	matches := func(c *ff.AVCodec) bool {
		if req.IsEncoder != nil && ff.AVCodec_is_encoder(c) != types.Value(req.IsEncoder) {
			return false
		}
		if req.IsDecoder != nil && ff.AVCodec_is_decoder(c) != types.Value(req.IsDecoder) {
			return false
		}
		if req.IsHardware != nil && isHardware(c) != types.Value(req.IsHardware) {
			return false
		}
		if req.Type != nil && c.Type() != ff.AVMediaType(types.Value(req.Type)) {
			return false
		}
		return true
	}

	var opaque uintptr
	var result CodecList
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if matches(codec) {
			result = append(result, NewCodec(codec))
		}
	}
	return result
}

// GetCodec returns an audio, video or subtitle codec by name: an encoder, or a
// decoder when there's no encoder, unless the request chooses which
func GetCodec(name string, req CodecGetRequest) (*Codec, error) {
	var codec *ff.AVCodec
	if req.IsEncoder == nil || types.Value(req.IsEncoder) {
		codec = ff.AVCodec_find_encoder_by_name(name)
	}
	if codec == nil && (req.IsEncoder == nil || !types.Value(req.IsEncoder)) {
		codec = ff.AVCodec_find_decoder_by_name(name)
	}
	if codec == nil {
		return nil, gomedia.ErrNotFound.Withf("codec %q is not found", name)
	} else if codec.Type() != ff.AVMEDIA_TYPE_AUDIO && codec.Type() != ff.AVMEDIA_TYPE_VIDEO && codec.Type() != ff.AVMEDIA_TYPE_SUBTITLE {
		return nil, gomedia.ErrBadParameter.Withf("codec %q is not an audio, video or subtitle codec", name)
	}

	return NewCodec(codec), nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func AudioOptionsForCodec(codec *ff.AVCodec) []Option {
	if codec == nil {
		return nil
	}

	// Bitrate Option
	bitrate := Option{
		Name:        OptionAudioBitrate,
		Description: "Audio bitrate in bits per second.",
		Type:        "int",
		Unit:        "bps",
	}

	// Sample Rate Option
	sample_rate := Option{
		Name:        OptionSampleRate,
		Description: "Sample rate in Hz.",
		Type:        "int",
		Unit:        "Hz",
		Min:         types.Ptr(0),
		Max:         types.Ptr(192000),
	}
	for i, rate := range codec.SupportedSamplerates() {
		if i == 0 {
			sample_rate.Default = uint64(rate)
		}
		sample_rate.Const = append(sample_rate.Const, OptionConst{
			Default: uint64(rate),
			Type:    "int",
		})
	}

	// Sample Format Option
	sample_format := Option{
		Name:        OptionSampleFormat,
		Description: "Audio sample format.",
		Type:        "string",
	}
	for i, format := range codec.SampleFormats() {
		if i == 0 {
			sample_format.Default = strings.TrimSpace(format.String())
		}
		sample_format.Const = append(sample_format.Const, OptionConst{
			Default: strings.TrimSpace(format.String()),
			Type:    "string",
		})
	}

	// Channel Layout Option
	channel_layout := Option{
		Name:        OptionChannelLayout,
		Description: "Audio channel layout.",
		Type:        "string",
	}
	for i, layout := range codec.ChannelLayouts() {
		if i == 0 {
			if desc, err := ff.AVUtil_channel_layout_describe(&layout); err == nil {
				channel_layout.Default = strings.TrimSpace(desc)
			}
		}
		if desc, err := ff.AVUtil_channel_layout_describe(&layout); err == nil {
			channel_layout.Const = append(channel_layout.Const, OptionConst{
				Default: strings.TrimSpace(desc),
				Type:    "string",
			})
		}
	}

	result := []Option{bitrate}
	if len(codec.Profiles()) > 0 {
		// Only advertise "profile" for codecs that actually declare one —
		// many codecs (e.g. flac, pcm_*) have no concept of it at all.
		// Codecs that expose profile only as their own private option
		// (e.g. libx264/libx265) still get it via the private-class
		// extraction in OptionsForCodec, without needing it added here.
		result = append(result, profileOptionForCodec(codec, OptionAudioProfile))
	}
	return append(result, sample_rate, sample_format, channel_layout)
}

func VideoOptionsForCodec(codec *ff.AVCodec) []Option {
	if codec == nil {
		return nil
	}
	return videoOptions(codec)
}

// videoOptions returns the options of every video encoder, with the values which an
// encoder takes, if there is one
func videoOptions(codec *ff.AVCodec) []Option {
	var formats []ff.AVPixelFormat
	var rates []ff.AVRational
	var profiles []ff.AVProfile
	if codec != nil {
		formats, rates, profiles = codec.PixelFormats(), codec.SupportedFramerates(), codec.Profiles()
	}

	// Bitrate Option
	bitrate := Option{
		Name:        OptionVideoBitrate,
		Description: "Video bitrate in bits per second.",
		Type:        "int",
		Unit:        "bps",
	}

	// Width Option
	width := Option{
		Name:        OptionWidth,
		Description: "Frame width in pixels.",
		Type:        "int",
		Unit:        "px",
	}

	// Height Option
	height := Option{
		Name:        OptionHeight,
		Description: "Frame height in pixels.",
		Type:        "int",
		Unit:        "px",
	}

	// Pixel Format Option
	pixel_format := Option{
		Name:        OptionPixelFormat,
		Description: "Video pixel format.",
		Type:        "string",
	}
	if !slices.ContainsFunc(formats, func(f ff.AVPixelFormat) bool { return !ff.AVUtil_pix_fmt_is_hwaccel(f) }) {
		// It's of the pixels on a device, which has its own formats
		formats = nil
	}
	for i, format := range formats {
		name := strings.TrimSpace(ff.AVUtil_get_pix_fmt_name(format))
		if i == 0 {
			pixel_format.Default = name
		}
		pixel_format.Const = append(pixel_format.Const, OptionConst{
			Default: name,
			Type:    "string",
		})
	}

	// Frame Rate Option
	frame_rate := Option{
		Name:        OptionFrameRate,
		Description: "Frame rate in frames per second.",
		Type:        "double",
		Unit:        "fps",
	}
	for i, rate := range rates {
		fps := ff.AVUtil_rational_q2d(rate)
		if i == 0 {
			frame_rate.Default = fps
		}
		frame_rate.Const = append(frame_rate.Const, OptionConst{
			Default: fps,
			Type:    "double",
		})
	}

	// Sample Aspect Ratio Option
	sample_aspect_ratio := Option{
		Name:        OptionSampleAspectRatio,
		Description: "Width of a pixel over its height, such as 4/3.",
		Type:        "string",
	}

	// Keyframe Interval Option, whose default depends on the codec
	keyframe_interval := Option{
		Name:        OptionKeyframeInterval,
		Description: "Most frames from one keyframe to the next, or zero for only keyframes.",
		Type:        "int",
		Min:         0,
		Max:         math.MaxInt32,
		Unit:        "frames",
	}

	result := []Option{bitrate}
	if len(profiles) > 0 {
		// Only advertise "profile" for codecs that actually declare one —
		// many codecs (e.g. rawvideo, mpeg4) have no concept of it at all.
		// Codecs that expose profile only as their own private option
		// (e.g. libx264/libx265) still get it via the private-class
		// extraction in OptionsForCodec, without needing it added here.
		result = append(result, profileOptionForCodec(codec, OptionVideoProfile))
	}
	result = append(result, width, height, pixel_format, frame_rate, sample_aspect_ratio, keyframe_interval)
	result = append(result, hardwareOptions()...)
	return append(result, colorOptions()...)
}

// profileOptionForCodec builds the shared "profile" Option (e.g. h264's
// baseline/main/high, or aac's LC/HE-AAC/HE-AACv2), listing every profile
// the codec advertises as a Const choice. name is OptionAudioProfile or
// OptionVideoProfile, since the two are distinct options.
func profileOptionForCodec(codec *ff.AVCodec, name string) Option {
	profile := Option{
		Name:        name,
		Description: "Codec profile.",
		Type:        "string",
	}
	for i, p := range codec.Profiles() {
		name := strings.TrimSpace(p.Name())
		if name == "" {
			continue
		}
		if i == 0 {
			profile.Default = name
		}
		profile.Const = append(profile.Const, OptionConst{
			Default: name,
			Type:    "string",
		})
	}
	return profile
}

// resolveProfileID looks up the AVProfile ID for name (case-insensitive). An
// empty name resolves to AV_PROFILE_UNKNOWN (the encoder picks its own
// default). Returns an error if name is set but not recognized by codec.
func resolveProfileID(codec *ff.AVCodec, name string) (int, error) {
	if name == "" {
		return ff.AV_PROFILE_UNKNOWN, nil
	}
	for _, p := range codec.Profiles() {
		if strings.EqualFold(strings.TrimSpace(p.Name()), name) {
			return p.ID(), nil
		}
	}
	return 0, gomedia.ErrBadParameter.Withf("unknown profile %q for codec %q", name, codec.Name())
}

func SubtitleOptionsForCodec(_ *ff.AVCodec) []Option {
	return nil
}

func OptionsForCodec(codec *ff.AVCodec) []Option {
	if codec == nil {
		return nil
	}

	// Codecs with no private class (e.g. raw pcm_* codecs, which have
	// nothing encoder-specific to configure) still get the universal
	// bitrate/sample_rate/sample_format/channel_layout options below —
	// only the codec-specific AVOption extraction is skipped for them.
	result := []Option{}
	if class := codec.PrivClass(); class != nil {
		ffopts := ff.AVUtil_opt_list_from_class(class)
		consts := make(map[string][]OptionConst, len(ffopts))
		for _, opt := range ffopts {
			if opt == nil {
				continue
			}
			if opt.Type() == ff.AV_OPT_TYPE_CONST {
				key := opt.Unit()
				consts[key] = append(consts[key], NewOptionConst(opt))
				continue
			}
			name := strings.TrimSpace(opt.Name())
			if name == "" {
				continue
			}
			// A codec's own private "profile" AVOption (e.g. libx264,
			// libx265, prores_ks) is renamed to the audio/video-qualified
			// name so it lands under the same catalog key as the synthetic
			// profile option built by AudioOptionsForCodec/VideoOptionsForCodec
			// below - letting the codec's own option dict take over for
			// codecs that declare no static codec.Profiles() list (see the
			// "profile" case in AudioProfileMeta.Set / VideoProfileMeta.Set).
			if name == privateProfile {
				switch codec.Type() {
				case ff.AVMEDIA_TYPE_AUDIO:
					name = OptionAudioProfile
				case ff.AVMEDIA_TYPE_VIDEO:
					name = OptionVideoProfile
				}
			}
			ffOption := NewOption(opt)
			ffOption.Name = name
			result = append(result, ffOption)
		}

		// Append the constants to the options
		for i, opt := range result {
			consts, exists := consts[opt.Unit]
			if exists && len(consts) > 0 {
				result[i].Const = consts
			}
		}
	}

	// The bitrate/sample_rate/pixel_format/etc. options below describe what
	// can be configured when *encoding* with this codec — they don't apply
	// to decoding, where the bitstream (not the caller) dictates format,
	// rate, etc. Decoders only get their own PrivClass-derived options
	// above, which is often none.
	if !codec.IsEncoder() {
		return result
	}

	// Return the options - and prepend audio video, subtitle options if applicable
	switch codec.Type() {
	case ff.AVMEDIA_TYPE_AUDIO:
		return append(AudioOptionsForCodec(codec), result...)
	case ff.AVMEDIA_TYPE_VIDEO:
		return append(VideoOptionsForCodec(codec), result...)
	case ff.AVMEDIA_TYPE_SUBTITLE:
		return append(SubtitleOptionsForCodec(codec), result...)
	default:
		return result
	}
}

func optionsForCodec(codec *ff.AVCodec) map[string]Option {
	if codec == nil {
		return nil
	}

	// Extract options
	opts := OptionsForCodec(codec)
	result := make(map[string]Option, len(opts))
	for _, opt := range opts {
		result[opt.Name] = opt
	}

	// Return the options
	return result
}
