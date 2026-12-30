package profile

import (
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	types "github.com/mutablelogic/go-server/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// FormatMeta identifies a format - its name, human-readable description,
// MIME type, and file extensions - independent of whether it's usable as an
// input, an output, or what codecs it supports. This is the subset of
// Format fit to embed in output that isn't specifically about container
// format capabilities, e.g. ProbeResponse.
type FormatMeta struct {
	Name        string `json:"name" help:"Format name." example:"mp4"`
	Description string `json:"description,omitempty" help:"Human-readable format description." example:"MP4 (MPEG-4 Part 14)"`
	Type        string `json:"type,omitempty" help:"MIME content type." example:"video/mp4"`
	Ext         string `json:"ext,omitempty" help:"File extensions associated with this format." example:"mp4,m4a,m4v"`
}

// Format is an output (muxer) format - or an input (demuxer) format,
// sharing the same shape with Audio/Video/Subtitle left empty, so both can
// appear together in a FormatList.
type Format struct {
	FormatMeta
	IsInput  bool     `json:"is_input,omitempty" help:"Whether this format can be used as an input (demuxer)." example:"true"`
	IsOutput bool     `json:"is_output,omitempty" help:"Whether this format can be used as an output (muxer)." example:"false"`
	Opts     []Option `json:"opts,omitempty" help:"Format-specific options."`
	Audio    []string `json:"audio,omitempty" help:"Audio codecs supported by this format; the first is the default." example:"[\"aac\"]"`
	Video    []string `json:"video,omitempty" help:"Video codecs supported by this format; the first is the default." example:"[\"h264\"]"`
	Subtitle []string `json:"subtitle,omitempty" help:"Subtitle codecs supported by this format; the first is the default." example:"[\"mov_text\"]"`
}

type FormatListRequest struct {
	Name     *string `json:"name,omitempty" help:"Filter by format name." placeholder:"mp4" example:"mp4"`
	Type     *string `json:"type,omitempty" help:"Filter by MIME content type." placeholder:"video/mp4" example:"video/mp4"`
	Ext      *string `json:"ext,omitempty" help:"Filter by file extension." placeholder:"mp4" example:"mp4"`
	IsInput  *bool   `json:"is_input,omitempty" help:"Filter by input capability." example:"true"`
	IsOutput *bool   `json:"is_output,omitempty" help:"Filter by output capability." example:"false"`
}

type FormatList []*Format

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewOutputFormat(format *ff.AVOutputFormat) *Format {
	if format == nil {
		return nil
	}

	// Iterate over all registered encoders to find the audio, video, and subtitle
	// codecs supported by this format.
	var audioCodecs []string
	var videoCodecs []string
	var subtitleCodecs []string
	var opaque uintptr
	for {
		codec := ff.AVCodec_iterate(&opaque)
		if codec == nil {
			break
		}
		if !ff.AVCodec_is_encoder(codec) {
			continue
		}
		if ff.AVFormat_query_codec(format, codec.ID(), ff.FF_COMPLIANCE_NORMAL) != 1 {
			continue
		}
		switch codec.Type() {
		case ff.AVMEDIA_TYPE_AUDIO:
			audioCodecs = append(audioCodecs, codec.Name())
		case ff.AVMEDIA_TYPE_VIDEO:
			videoCodecs = append(videoCodecs, codec.Name())
		case ff.AVMEDIA_TYPE_SUBTITLE:
			subtitleCodecs = append(subtitleCodecs, codec.Name())
		}
	}

	return &Format{
		FormatMeta: FormatMeta{
			Name:        format.Name(),
			Description: format.LongName(),
			Type:        format.MimeTypes(),
			Ext:         format.Extensions(),
		},
		IsOutput: true,
		Opts:     OptionsForFormat(format),
		Audio:    withDefaultFirst(audioCodecs, format.AudioCodec()),
		Video:    withDefaultFirst(videoCodecs, format.VideoCodec()),
		Subtitle: withDefaultFirst(subtitleCodecs, format.SubtitleCodec()),
	}
}

// NewInputFormat builds a Format from an input (demuxer) format. Unlike
// NewOutputFormat, there's no meaningful Audio/Video/Subtitle codec list to
// populate - "default codec to encode with" is an output-format concept a
// demuxer doesn't have - so those fields are left empty.
func NewInputFormat(format *ff.AVInputFormat) *Format {
	if format == nil {
		return nil
	}

	return &Format{
		FormatMeta: FormatMeta{
			Name:        format.Name(),
			Description: format.LongName(),
			Type:        format.MimeTypes(),
			Ext:         format.Extensions(),
		},
		IsInput: true,
		Opts:    OptionsForInputFormat(format),
	}
}

// withDefaultFirst reorders codecs so the format's actual default codec (as
// declared by FFmpeg itself, via AVOutputFormat's audio_codec/video_codec/
// subtitle_codec) is first - codecs is otherwise in whatever order iterating
// the codec registry happened to produce, which has no relationship to which
// one the format actually prefers.
func withDefaultFirst(codecs []string, id ff.AVCodecID) []string {
	if id == ff.AV_CODEC_ID_NONE {
		return codecs
	}
	encoder := ff.AVCodec_find_encoder(id)
	if encoder == nil {
		return codecs
	}
	name := encoder.Name()
	for i, codec := range codecs {
		if codec != name {
			continue
		}
		if i == 0 {
			return codecs
		}
		out := make([]string, 0, len(codecs))
		out = append(out, name)
		out = append(out, codecs[:i]...)
		return append(out, codecs[i+1:]...)
	}
	return codecs
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r Format) String() string {
	return types.Stringify(r)
}

func (r FormatList) String() string {
	return types.Stringify(r)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

func OptionsForFormat(format *ff.AVOutputFormat) []Option {
	if format == nil {
		return nil
	}
	return optionsForClass(format.PrivClass())
}

func OptionsForInputFormat(format *ff.AVInputFormat) []Option {
	if format == nil {
		return nil
	}
	return optionsForClass(format.PrivClass())
}

func optionsForClass(class *ff.AVClass) []Option {
	if class == nil {
		return nil
	}

	// Extract options
	ffopts := ff.AVUtil_opt_list_from_class(class)
	consts := make(map[string][]OptionConst, len(ffopts))
	result := make([]Option, 0, len(ffopts))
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
		result = append(result, NewOption(opt))
	}

	// Append the constants to the options
	for i, opt := range result {
		consts, exists := consts[opt.Name]
		if exists && len(consts) > 0 {
			result[i].Const = consts
		}
	}

	// Return the result
	return result
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS - LIST

// ListFormats returns the formats which are built in, and match the request:
// those which can be read, then those which can be written, without devices,
// which ListDevices returns
func ListFormats(req FormatListRequest) FormatList {
	// Match helper. Name/MimeTypes/Extensions are each a single string that
	// FFmpeg comma-joins when a format has more than one (e.g. mp4's
	// extensions are "mp4,m4a,m4v"), so filters match against any one token
	// rather than the field as a whole.
	matches := func(name, mimeTypes, extensions string, isInput, isOutput bool) bool {
		if req.Name != nil && !hasToken(name, types.Value(req.Name)) {
			return false
		}
		if req.Type != nil && !hasToken(mimeTypes, types.Value(req.Type)) {
			return false
		}
		if req.Ext != nil && !hasToken(extensions, types.Value(req.Ext)) {
			return false
		}
		if req.IsInput != nil && isInput != types.Value(req.IsInput) {
			return false
		}
		if req.IsOutput != nil && isOutput != types.Value(req.IsOutput) {
			return false
		}
		return true
	}

	// Device-specific demuxers/muxers (avfoundation, v4l2, alsa, ...) are
	// registered into the same global list that AVFormat_demuxer_iterate and
	// AVFormat_muxer_iterate walk, but they're exposed separately via
	// ListDevices, so build the set of their names here to exclude them below.
	inputDevices := make(map[string]bool)
	for d := ff.AVDevice_input_audio_device_first(); d != nil; d = ff.AVDevice_input_audio_device_next(d) {
		inputDevices[d.Name()] = true
	}
	for d := ff.AVDevice_input_video_device_first(); d != nil; d = ff.AVDevice_input_video_device_next(d) {
		inputDevices[d.Name()] = true
	}
	outputDevices := make(map[string]bool)
	for d := ff.AVDevice_output_audio_device_first(); d != nil; d = ff.AVDevice_output_audio_device_next(d) {
		outputDevices[d.Name()] = true
	}
	for d := ff.AVDevice_output_video_device_first(); d != nil; d = ff.AVDevice_output_video_device_next(d) {
		outputDevices[d.Name()] = true
	}

	var result FormatList
	var input, output uintptr
	for format := ff.AVFormat_demuxer_iterate(&input); format != nil; format = ff.AVFormat_demuxer_iterate(&input) {
		if !inputDevices[format.Name()] && matches(format.Name(), format.MimeTypes(), format.Extensions(), true, false) {
			result = append(result, NewInputFormat(format))
		}
	}
	for format := ff.AVFormat_muxer_iterate(&output); format != nil; format = ff.AVFormat_muxer_iterate(&output) {
		if !outputDevices[format.Name()] && matches(format.Name(), format.MimeTypes(), format.Extensions(), false, true) {
			result = append(result, NewOutputFormat(format))
		}
	}
	return result
}

// GetFormat returns a format by name, which can be written, or when there's
// none, which can be read
func GetFormat(name string) (*Format, error) {
	if format := ff.AVFormat_guess_format(name, "", ""); format != nil {
		return NewOutputFormat(format), nil
	}
	if format := ff.AVFormat_find_input_format(name); format != nil {
		return NewInputFormat(format), nil
	}

	return nil, gomedia.ErrNotFound.Withf("format %q is not found", name)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// hasToken reports whether value equals (case-insensitively) one of the
// comma-separated tokens in field.
func hasToken(field, value string) bool {
	for _, token := range strings.Split(field, ",") {
		if strings.EqualFold(strings.TrimSpace(token), value) {
			return true
		}
	}
	return false
}
