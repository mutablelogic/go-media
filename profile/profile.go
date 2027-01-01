package profile

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type Profile interface {
	Type() CodecType            // Type for this profile
	Codec() *Codec              // Codec for this profile
	Par() *ff.AVCodecParameters // Codec parameters for this profile
	TimeBase() *ff.AVRational   // Time base for this profile
	Options() json.RawMessage   // Additional codec-specific options
}

// ProfileMetaAudio holds the audio-specific fields of a ProfileMeta - the
// canonical definition of "audio encoding parameters", embedded both here
// (for StreamProfile, whose values are derived from demuxed codec
// parameters) and in AudioProfileMeta (whose values are user-configured),
// so the two can't drift out of sync with each other.
type ProfileMetaAudio struct {
	Bitrate       *uint64 `json:"audio_bitrate,omitempty"`  // bps
	Profile       *string `json:"audio_profile,omitempty"`  // Codec profile; "LC", "HE-AAC", ...
	SampleRate    *uint64 `json:"sample_rate,omitempty"`    // Hz
	SampleFormat  *string `json:"sample_format,omitempty"`  // Audio sample format; "fltp", "s16"
	ChannelLayout *string `json:"channel_layout,omitempty"` // Audio channel layout; "mono", "stereo"
}

// ProfileMetaVideo holds the video-specific fields of a ProfileMeta - see
// ProfileMetaAudio's doc comment; VideoProfileMeta embeds this the same way.
type ProfileMetaVideo struct {
	Bitrate     *uint64  `json:"video_bitrate,omitempty"` // bps
	Profile     *string  `json:"video_profile,omitempty"` // Codec profile; "high", "main", "baseline"
	Width       *uint64  `json:"width,omitempty"`         // Frame width in pixels
	Height      *uint64  `json:"height,omitempty"`        // Frame height in pixels
	PixelFormat *string  `json:"pixel_format,omitempty"`  // Video pixel format; "yuv420p", "nv12"
	FrameRate   *float64 `json:"frame_rate,omitempty"`    // Frames per second

	// Width of a pixel over its height; "1/1", "4/3"
	SampleAspectRatio *string `json:"sample_aspect_ratio,omitempty"`

	Color
}

// ProfileMetaStream holds the fields specific to a stream already discovered
// in a media file - as opposed to a codec configuration to encode with -
// so it's only populated for a StreamProfile.
type ProfileMetaStream struct {
	Index       int              `json:"index"`
	Disposition ff.AVDisposition `json:"disposition,omitempty"`
	TimeBase    *ff.AVRational   `json:"timebase,omitempty"`
	Metadata    []Metadata       `json:"metadata,omitempty"`
}

// ProfileMeta is a JSON representation of a Profile, uniform across
// AudioProfile, VideoProfile, SubtitleProfile, and StreamProfile.
// Audio/Video carry their type-specific fields; Subtitle has none beyond
// Options, which is already common to every profile type. A StreamProfile
// additionally carries Stream, describing the demuxed stream itself rather
// than its codec configuration.
type ProfileMeta struct {
	Type    CodecType       `json:"type"`
	Codec   *CodecMeta      `json:"codec,omitempty"`
	Options json.RawMessage `json:"options,omitempty"`

	*ProfileMetaAudio
	*ProfileMetaVideo
	*ProfileMetaStream
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// NewProfileMeta builds a JSON representation of any Profile implementation.
func NewProfileMeta(p Profile) *ProfileMeta {
	if p == nil {
		return nil
	}

	meta := &ProfileMeta{
		Type:    p.Type(),
		Options: p.Options(),
	}
	if codec := p.Codec(); codec != nil {
		meta.Codec = &codec.CodecMeta
	}

	switch v := p.(type) {
	case *AudioProfile:
		meta.ProfileMetaAudio = &v.ProfileMetaAudio
	case *VideoProfile:
		meta.ProfileMetaVideo = &v.ProfileMetaVideo
	case StreamProfile:
		populateProfileMetaStream(meta, &v)
	case *StreamProfile:
		populateProfileMetaStream(meta, v)
	}

	return meta
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// newPar returns codec parameters with FFmpeg's defaults. Those of some fields
// aren't zero: a level of zero is one which was asked for, and a color space of
// zero is RGB. The pixel or sample format is zero, which is yuv420p or u8, until
// it's set.
func newPar() ff.AVCodecParameters {
	par := ff.AVCodec_parameters_alloc()
	if par == nil {
		panic("unable to allocate codec parameters")
	}
	defer ff.AVCodec_parameters_free(par)
	par.SetPixelFormat(0)

	// It has no memory of its own
	return *par
}

// populateProfileMetaStream fills in meta's Stream block, plus its
// Audio/Video block derived from the stream's demuxed codec parameters (a
// StreamProfile has no native Bitrate/SampleRate/Width/... fields of its
// own, unlike Audio/VideoProfile).
func populateProfileMetaStream(meta *ProfileMeta, v *StreamProfile) {
	meta.ProfileMetaStream = &ProfileMetaStream{
		Index:       v.index,
		Disposition: v.disposition,
		TimeBase:    v.TimeBase(),
		Metadata:    NewMetadataList(v.metadata),
	}
	// v.codec (and so meta.Codec, set above from Codec()) is nil whenever
	// this build has no decoder registered for the stream's codec - common
	// for e.g. DVB teletext/EPG streams. The ID itself, and its name and
	// description, are still known from ffmpeg's static codec descriptor
	// table regardless, so fall back to that rather than dropping codec
	// identification from the output entirely.
	if meta.Codec == nil {
		if id := v.par.CodecID(); id != ff.AV_CODEC_ID_NONE {
			meta.Codec = &CodecMeta{
				Name:        id.String(),
				Description: id.LongName(),
				Type:        v.Type(),
			}
		}
	}
	switch v.Type() {
	case CodecType(ff.AVMEDIA_TYPE_AUDIO):
		meta.ProfileMetaAudio = profileMetaAudioFromPar(v.Par(), v.codec)
	case CodecType(ff.AVMEDIA_TYPE_VIDEO):
		meta.ProfileMetaVideo = profileMetaVideoFromPar(v.Par(), v.codec)
	}
}

// profileNameForID looks up a codec's declared profile name by numeric ID -
// the reverse of resolveProfileID (audio.go/video.go) - or nil if the codec
// declares no such profile.
func profileNameForID(codec *ff.AVCodec, id int) *string {
	if codec == nil || id == ff.AV_PROFILE_UNKNOWN {
		return nil
	}
	for _, p := range codec.Profiles() {
		if p.ID() == id {
			name := p.Name()
			return &name
		}
	}
	return nil
}

// parseAspectRatio returns a ratio written as "4/3" or "4:3"
func parseAspectRatio(text string) (ff.AVRational, error) {
	num, den, ok := strings.Cut(strings.Replace(text, ":", "/", 1), "/")
	if ok {
		num, err := strconv.ParseInt(num, 10, 32)
		if err == nil && num > 0 {
			if den, err := strconv.ParseInt(den, 10, 32); err == nil && den > 0 {
				return ff.AVUtil_rational(int(num), int(den)), nil
			}
		}
	}
	return ff.AVRational{}, gomedia.ErrBadParameter.Withf("invalid sample aspect ratio %q", text)
}

func profileMetaAudioFromPar(par *ff.AVCodecParameters, codec *ff.AVCodec) *ProfileMetaAudio {
	if par == nil {
		return nil
	}
	meta := &ProfileMetaAudio{
		Profile: profileNameForID(codec, par.Profile()),
	}
	if v := par.BitRate(); v > 0 {
		meta.Bitrate = types.Ptr(uint64(v))
	}
	if v := par.SampleRate(); v > 0 {
		meta.SampleRate = types.Ptr(uint64(v))
	}
	if v := par.SampleFormat(); v != ff.AV_SAMPLE_FMT_NONE {
		s := v.String()
		meta.SampleFormat = &s
	}
	if ch := par.ChannelLayout(); ch.NumChannels() > 0 {
		if desc, err := ff.AVUtil_channel_layout_describe(&ch); err == nil {
			meta.ChannelLayout = &desc
		}
	}
	return meta
}

func profileMetaVideoFromPar(par *ff.AVCodecParameters, codec *ff.AVCodec) *ProfileMetaVideo {
	if par == nil {
		return nil
	}
	meta := &ProfileMetaVideo{
		Profile: profileNameForID(codec, par.Profile()),
	}
	if v := par.BitRate(); v > 0 {
		meta.Bitrate = types.Ptr(uint64(v))
	}
	if v := par.Width(); v > 0 {
		meta.Width = types.Ptr(uint64(v))
	}
	if v := par.Height(); v > 0 {
		meta.Height = types.Ptr(uint64(v))
	}
	if v := par.PixelFormat(); v != ff.AV_PIX_FMT_NONE {
		s := v.String()
		meta.PixelFormat = &s
	}
	if v := par.SampleAspectRatio(); v.Num() > 0 && v.Den() > 0 {
		meta.SampleAspectRatio = types.Ptr(fmt.Sprintf("%d/%d", v.Num(), v.Den()))
	}
	meta.Color = NewColor(par)

	// FrameRate is deliberately left nil: AVCodecParameters has no frame
	// rate field of its own (it's a stream-level property), and a demuxed
	// stream's timebase is just the container's native clock granularity,
	// not reliably 1/frame-rate the way a VideoProfile being configured
	// for encoding deliberately sets it (see VideoProfileMeta.setPar).
	return meta
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// Audio options
	OptionAudioBitrate  = "audio_bitrate"
	OptionAudioProfile  = "audio_profile"
	OptionSampleRate    = "sample_rate"
	OptionSampleFormat  = "sample_format"
	OptionChannelLayout = "channel_layout"

	// Video options
	OptionHardware     = "hardware" // HardwareNone, HardwareAuto, HardwareRequired, or a type of device
	OptionDevice       = "device"   // Which one, such as "/dev/dri/renderD128"
	OptionVideoBitrate = "video_bitrate"
	OptionVideoProfile = "video_profile"
	OptionWidth        = "width"
	OptionHeight       = "height"
	OptionPixelFormat  = "pixel_format"
	OptionFrameRate    = "frame_rate"

	OptionSampleAspectRatio = "sample_aspect_ratio"

	// The most frames from one keyframe to the next, as FFmpeg names it
	OptionKeyframeInterval = "g"

	OptionColorSpace     = "color_space"
	OptionColorRange     = "color_range"
	OptionColorPrimaries = "color_primaries"
	OptionColorTransfer  = "color_transfer"

	// Where chroma samples are, and what HDR10 video was made for
	OptionChromaLocation   = "chroma_location"
	OptionMasteringDisplay = "mastering_display"
	OptionContentLight     = "content_light_level"
)
