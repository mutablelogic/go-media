package profile

import (
	"encoding/json"
	"errors"
	"math"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type VideoProfileMeta struct {
	Name string `json:"codec"` // "libx264", "libx265", "copy", ...
	ProfileMetaVideo
	Opts json.RawMessage `json:"options,omitempty"` // Additional codec options

	// Unexported fields
	codec    *ff.AVCodec          `json:"-"` // Internal codec
	par      ff.AVCodecParameters `json:"-"` // Internal parameters
	timebase ff.AVRational        `json:"-"` // Internal timebase
	opts     map[string]Option    `json:"-"` // Internal codec options
}

type VideoProfile struct {
	VideoProfileMeta
}

var _ Profile = (*VideoProfile)(nil)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewVideoProfile(codec string) (*VideoProfile, error) {
	// Create a new video profile with default values
	encoder := ff.AVCodec_find_encoder_by_name(codec)
	if encoder == nil {
		return nil, gomedia.ErrBadParameter.Withf("codec %q is not found", codec)
	} else if encoder.Type() != ff.AVMEDIA_TYPE_VIDEO || encoder.IsEncoder() == false {
		return nil, gomedia.ErrBadParameter.Withf("codec %q is not a video encoding codec", codec)
	}

	self := &VideoProfile{
		VideoProfileMeta: VideoProfileMeta{
			Name:  encoder.Name(),
			codec: encoder,
			opts:  optionsForCodec(encoder),
		},
	}

	// Update internal codec parameters and timebase
	if err := self.setPar(); err != nil {
		return nil, err
	}

	// Return success
	return self, nil
}

////////////////////////////////////////////////////////////////////////////////
// MARSHALING

// UnmarshalJSON is required because codec/par/timebase/opts are unexported
// (see NewVideoProfile) - without it, a client decoding a VideoProfile from
// JSON would get one with a valid Name but a nil codec, which panics the
// first time it's used (e.g. writer.WithProfile). Resolves the codec from
// the decoded Name, exactly as NewVideoProfile does, then rebuilds par from
// whichever exported fields (Bitrate, Width, ...) were decoded.
func (r *VideoProfile) UnmarshalJSON(data []byte) error {
	type alias VideoProfile
	aux := (*alias)(r)
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}

	encoder := ff.AVCodec_find_encoder_by_name(r.Name)
	if encoder == nil {
		return gomedia.ErrBadParameter.Withf("codec %q is not found", r.Name)
	} else if encoder.Type() != ff.AVMEDIA_TYPE_VIDEO || encoder.IsEncoder() == false {
		return gomedia.ErrBadParameter.Withf("codec %q is not a video encoding codec", r.Name)
	}
	r.codec = encoder
	r.opts = optionsForCodec(encoder)

	return r.setPar()
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r VideoProfile) String() string {
	return types.Stringify(r)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - PROFILE INTERFACE

func (r VideoProfile) Type() CodecType {
	if r.codec == nil {
		return CodecType(ff.AVMEDIA_TYPE_UNKNOWN)
	}
	return CodecType(r.codec.Type())
}

func (r VideoProfile) Codec() *Codec {
	if r.codec == nil {
		return nil
	}
	return NewCodec(r.codec)
}

func (r VideoProfile) Par() *ff.AVCodecParameters {
	return types.Ptr(r.par)
}

func (r VideoProfile) TimeBase() *ff.AVRational {
	if r.timebase.Num() == 0 {
		return nil
	}
	return types.Ptr(r.timebase)
}

func (r VideoProfile) Options() json.RawMessage {
	return r.Opts
}

// Clone returns a copy of the profile, whose codec parameters are its own, so
// that setting an option of either doesn't change the other
func (r *VideoProfile) Clone() (*VideoProfile, error) {
	clone := *r
	clone.par = ff.AVCodecParameters{}
	if err := clone.setPar(); err != nil {
		return nil, err
	}
	return &clone, nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - GET/SET OPTIONS

// Set a video profile option. If value is nil, the option is removed. The
// profile is unchanged when there's an error.
func (r *VideoProfileMeta) Set(name string, value any) error {
	meta, opts := r.ProfileMetaVideo, r.Opts
	err := r.set(name, value)
	if err != nil {
		r.ProfileMetaVideo, r.Opts = meta, opts
		return errors.Join(err, r.setPar())
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - GET/SET OPTIONS

func (r *VideoProfileMeta) set(name string, value any) error {
	// Check for existing option
	opt, exists := r.opts[name]
	if !exists {
		return gomedia.ErrBadParameter.Withf("option %q is not supported by codec %q", name, r.Name)
	}

	// Unmarshal the options JSON into a map
	var opts map[string]any
	if r.Opts == nil {
		opts = make(map[string]any)
	} else if err := json.Unmarshal(r.Opts, &opts); err != nil {
		return err
	}

	// Remove existing option
	if value == nil {
		switch name {
		case OptionVideoBitrate:
			r.Bitrate = nil
		case OptionVideoProfile:
			if len(r.codec.Profiles()) > 0 {
				r.Profile = nil
			} else {
				delete(opts, privateProfile)
			}
		case OptionWidth:
			r.Width = nil
		case OptionHeight:
			r.Height = nil
		case OptionPixelFormat:
			r.PixelFormat = nil
		case OptionFrameRate:
			r.FrameRate = nil
		case OptionSampleAspectRatio:
			r.SampleAspectRatio = nil
		case OptionColorSpace, OptionColorRange, OptionColorPrimaries, OptionColorTransfer,
			OptionChromaLocation, OptionMasteringDisplay, OptionContentLight:
			*r.Color.option(name) = nil
		default:
			delete(opts, name)
		}
	} else if value, err := opt.Validate(value); err != nil {
		return err
	} else {
		// Set the option value
		switch name {
		case OptionVideoBitrate:
			r.Bitrate, err = optionUint(name, value, math.MaxInt64)
		case OptionVideoProfile:
			// Some encoders (e.g. libx264, libx265) expose "profile" only as
			// their own private string option rather than the generic
			// AVCodecParameters.profile field, and don't declare anything
			// in codec.Profiles() — for those, defer to the codec's own
			// option dict instead of the dedicated numeric field.
			if len(r.codec.Profiles()) > 0 {
				r.Profile, err = optionString(name, value)
			} else {
				opts[privateProfile] = value
			}
		case OptionWidth:
			r.Width, err = optionUint(name, value, math.MaxInt32)
		case OptionHeight:
			r.Height, err = optionUint(name, value, math.MaxInt32)
		case OptionPixelFormat:
			r.PixelFormat, err = optionString(name, value)
		case OptionFrameRate:
			r.FrameRate, err = optionFloat(name, value)
		case OptionSampleAspectRatio:
			r.SampleAspectRatio, err = optionString(name, value)
		case OptionColorSpace, OptionColorRange, OptionColorPrimaries, OptionColorTransfer,
			OptionChromaLocation, OptionMasteringDisplay, OptionContentLight:
			*r.Color.option(name), err = optionString(name, value)
		default:
			opts[name] = value
		}
		if err != nil {
			return err
		}
	}

	// Set the option value in the options map
	if optsJSON, err := json.Marshal(opts); err != nil {
		return err
	} else {
		r.Opts = optsJSON
	}

	// Set the internal codec parameters and timebase
	if err := r.setPar(); err != nil {
		return err
	}

	// Return success
	return nil
}

func (r *VideoProfileMeta) setPar() error {
	// Check for codec
	if r.codec == nil {
		return gomedia.ErrInternalError.With("codec is not set")
	}

	// Start again, so an option which is removed has no value
	r.par, r.timebase = newPar(), ff.AVRational{}
	r.par.SetCodecType(r.codec.Type())
	r.par.SetCodecID(r.codec.ID())

	// Profile
	if id, err := resolveProfileID(r.codec, types.Value(r.Profile)); err != nil {
		return err
	} else {
		r.par.SetProfile(id)
	}

	// Bitrate
	if bitrate := types.Value(r.Bitrate); bitrate > 0 {
		r.par.SetBitRate(int64(bitrate))
	}

	// Pixel format
	if pixelformat := types.Value(r.PixelFormat); pixelformat != "" {
		if pixelformat_ := ff.AVUtil_get_pix_fmt(pixelformat); pixelformat_ == ff.AV_PIX_FMT_NONE {
			return gomedia.ErrBadParameter.Withf("unknown pixel format %q", pixelformat)
		} else {
			r.par.SetPixelFormat(pixelformat_)
		}
	}

	// Width, height
	if width := types.Value(r.Width); width > 0 {
		r.par.SetWidth(int(width))
	}
	if height := types.Value(r.Height); height > 0 {
		r.par.SetHeight(int(height))
	}

	// Sample aspect ratio, which isn't known when it's 0/1
	sar := ff.AVUtil_rational(0, 1)
	if ratio := types.Value(r.SampleAspectRatio); ratio != "" {
		var err error
		if sar, err = parseAspectRatio(ratio); err != nil {
			return err
		}
	}
	r.par.SetSampleAspectRatio(sar)

	// Color
	if err := r.Color.set(&r.par); err != nil {
		return err
	}

	// Frame rate: the timebase is the reciprocal of the frame rate, in the
	// same way an audio profile's timebase is the reciprocal of its sample
	// rate (one tick per frame instead of one tick per sample).
	if framerate := types.Value(r.FrameRate); framerate > 0 {
		r.timebase = ff.AVUtil_rational_invert(ff.AVUtil_rational_d2q(framerate, 0))
	}

	// Return success
	return nil
}
