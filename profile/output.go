package profile

import (
	"encoding/json"
	"math"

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

// Supports returns whether the format can have a stream with a profile's codec,
// such as one of a reader's to copy
func (o *Output) Supports(p Profile) bool {
	if o == nil || o.ctx == nil || p == nil {
		return false
	}
	return ff.AVFormat_query_codec(o.ctx, p.Par().CodecID(), ff.FF_COMPLIANCE_NORMAL) != 0
}
