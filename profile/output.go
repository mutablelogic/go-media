package profile

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type OutputMeta struct {
	Description string             `json:"description,omitempty"` // Format description
	Opts        json.RawMessage    `json:"options,omitempty"`     // Additional format options
	ctx         *ff.AVOutputFormat `json:"-"`                     // Internal format
}

type Output struct {
	Format string `json:"format"` // Format name, e.g. "mp4", "mkv", "flv", ...
	OutputMeta
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// OutputWithName returns an output by the name of its format, such as "mp4", or
// nil when there's none
func OutputWithName(format string) *Output {
	ctx := ff.AVFormat_guess_format(format, "", "")
	if ctx == nil {
		return nil
	}
	return &Output{
		Format: format,
		OutputMeta: OutputMeta{
			ctx: ctx,
		},
	}
}

// OutputForFile returns the output for a file, from the extension of its name:
// "matroska" for "video.mkv"
func OutputForFile(name string) (*Output, error) {
	ctx := ff.AVFormat_guess_format("", name, "")
	if name == "" || ctx == nil {
		return nil, gomedia.ErrNotFound.Withf("no output format for the extension of %q", name)
	}
	return &Output{
		Format: ctx.Name(),
		OutputMeta: OutputMeta{
			ctx: ctx,
		},
	}, nil
}

////////////////////////////////////////////////////////////////////////////////
// MARSHALING

// UnmarshalJSON is required because ctx is unexported (see OutputWithName) -
// without it, a client decoding an Output from JSON would get one with a
// valid Format but a nil Context(), which every consumer (e.g. writer.Create)
// treats as "no such format". Resolves ctx from the decoded Format, exactly
// as OutputWithName does.
func (o *Output) UnmarshalJSON(data []byte) error {
	type alias Output
	aux := (*alias)(o)
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}

	ctx := ff.AVFormat_guess_format(o.Format, "", "")
	if ctx == nil {
		return gomedia.ErrBadParameter.Withf("output format %q is not found", o.Format)
	}
	o.ctx = ctx

	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PROPERTIES

func (o *OutputMeta) Context() *ff.AVOutputFormat {
	return o.ctx
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Set sets one of the format's options, as FFmpeg names it, such as "movflags"
// for "mp4", to text, a number or a bool, or removes it when the value is nil.
// Creating a writer is an error when the format doesn't have an option. GetFormat
// returns those it has.
func (o *Output) Set(name string, value any) error {
	if o == nil {
		return gomedia.ErrBadParameter.With("the output is nil")
	}
	if name == "" {
		return gomedia.ErrBadParameter.With("the option has no name")
	}
	switch value.(type) {
	case nil, string, bool:
		// Taken as they are
	default:
		if v, ok := numericValue(value); !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return gomedia.ErrBadParameter.Withf("option %q must be text, a number or a bool, not %v", name, value)
		}
	}

	// Options are kept as they are in JSON, so a number isn't rounded
	opts := make(map[string]json.RawMessage)
	if len(o.Opts) > 0 {
		if err := json.Unmarshal(o.Opts, &opts); err != nil {
			return gomedia.ErrBadParameter.Withf("invalid output options: %w", err)
		}
		if opts == nil { // They're "null"
			opts = make(map[string]json.RawMessage)
		}
	}
	if value == nil {
		delete(opts, name)
	} else if data, err := json.Marshal(value); err != nil {
		return err
	} else {
		opts[name] = data
	}
	if len(opts) == 0 {
		o.Opts = nil
		return nil
	}
	data, err := json.Marshal(opts)
	if err != nil {
		return err
	}
	o.Opts = data
	return nil
}

// The codecs of formats for which FFmpeg doesn't know whether they can have one,
// which are those that their streams can be read as
var (
	oggCodecs    = []string{"flac", "opus", "speex", "theora", "vorbis", "vp8"}
	mpegtsCodecs = []string{
		"aac", "aac_latm", "ac3", "arib_caption", "avs2", "avs3", "cavs", "dirac", "dts", "dvb_subtitle",
		"dvb_teletext", "eac3", "h264", "hdmv_pgs_subtitle", "hdmv_text_subtitle", "hevc", "klv", "mp2", "mp3",
		"mpeg1video", "mpeg2video", "mpeg4", "opus", "pcm_bluray", "smpte_2038", "timed_id3", "truehd", "vc1", "vvc",
	}
	formatCodecs = map[string][]string{
		"ogg": oggCodecs, "oga": oggCodecs, "ogv": oggCodecs, "opus": oggCodecs, "spx": oggCodecs,
		"mpegts": mpegtsCodecs, "hls": append([]string{"webvtt"}, mpegtsCodecs...),
	}
)

// Supports returns whether the format can have a stream with a profile's codec,
// such as one of a reader's to copy. It's true when that isn't known, as for a few
// formats, such as RTP, so writing one can still be an error.
func (o *Output) Supports(p Profile) bool {
	if o == nil || o.ctx == nil || p == nil {
		return false
	}
	codec := p.Par().CodecID()
	if codec == ff.AV_CODEC_ID_NONE {
		return false
	}
	if codecs, exists := formatCodecs[o.ctx.Name()]; exists {
		return slices.Contains(codecs, codec.Name())
	}
	return ff.AVFormat_query_codec(o.ctx, codec, ff.FF_COMPLIANCE_NORMAL) != 0
}

// SupportsArtwork returns whether the format can have artwork, such as cover art,
// which is read again as artwork. AIFF can when its option "write_id3v2" is on, and
// MP4 can unless its options are for a fragmented file. Which types of image it can
// have depends on the format.
func (o *Output) SupportsArtwork() bool {
	if o == nil || o.ctx == nil {
		return false
	}
	switch o.ctx.Name() {
	case "mp3", "flac", "matroska", "ogg", "oga", "ogv", "opus", "spx", "wtv":
		return true
	case "mp4", "ipod", "f4v":
		return !o.fragmented()
	case "aiff":
		// The names which FFmpeg has for true
		switch strings.ToLower(o.option("write_id3v2")) {
		case "1", "true", "y", "yes", "enable", "enabled", "on":
			return true
		}
	}
	return false
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// option returns the value of an option as text, or an empty string when it isn't set
func (o *Output) option(name string) string {
	var opts map[string]any
	if err := json.Unmarshal(o.Opts, &opts); err != nil || opts[name] == nil {
		return ""
	}
	return fmt.Sprint(opts[name])
}

// fragmented returns whether the options of a format such as MP4 write a file in
// fragments, whose header is written before its artwork would be
func (o *Output) fragmented() bool {
	for _, name := range []string{"frag_duration", "frag_size"} {
		if value := o.option(name); value != "" && value != "0" {
			return true
		}
	}

	// Flags are names, each after a "+" or "-", which adds or removes it
	on, remove := false, false
	for flags := o.option("movflags"); flags != ""; {
		n := strings.IndexAny(flags, "+-")
		if n == 0 {
			remove, flags = flags[0] == '-', flags[1:]
			continue
		} else if n < 0 {
			n = len(flags)
		}
		switch flags[:n] {
		case "empty_moov", "delay_moov", "frag_keyframe", "frag_every_frame", "frag_custom", "hybrid_fragmented", "dash", "cmaf":
			on = on || !remove
		}
		flags = flags[n:]
	}
	return on
}
