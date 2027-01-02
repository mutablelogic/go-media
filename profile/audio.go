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

type AudioProfileMeta struct {
	ProfileMetaAudio
	Opts json.RawMessage `json:"options,omitempty"` // Additional codec options

	// Unexported fields
	codec    *ff.AVCodec          `json:"-"` // Internal codec
	par      ff.AVCodecParameters `json:"-"` // Internal parameters
	timebase ff.AVRational        `json:"-"` // Internal timebase
	opts     map[string]Option    `json:"-"` // Internal codec options
}

type AudioProfile struct {
	Name string `json:"codec"` // "aac", "libmp3lame", "copy", ...
	AudioProfileMeta
}

var _ Profile = (*AudioProfile)(nil)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func NewAudioProfile(codec string) (*AudioProfile, error) {
	// Create a new audio profile with default values
	encoder := ff.AVCodec_find_encoder_by_name(codec)
	if encoder == nil {
		return nil, gomedia.ErrBadParameter.Withf("codec %q is not found", codec)
	} else if encoder.Type() != ff.AVMEDIA_TYPE_AUDIO || encoder.IsEncoder() == false {
		return nil, gomedia.ErrBadParameter.Withf("codec %q is not an audio encoding codec", codec)
	}

	self := &AudioProfile{
		Name: encoder.Name(),
		AudioProfileMeta: AudioProfileMeta{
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
// (see NewAudioProfile) - without it, a client decoding an AudioProfile from
// JSON would get one with a valid Name but a nil codec, which panics the
// first time it's used (e.g. writer.WithProfile). Resolves the codec from
// the decoded Name, exactly as NewAudioProfile does, then rebuilds par from
// whichever exported fields (Bitrate, SampleRate, ...) were decoded.
func (r *AudioProfile) UnmarshalJSON(data []byte) error {
	type alias AudioProfile
	aux := (*alias)(r)
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}

	encoder := ff.AVCodec_find_encoder_by_name(r.Name)
	if encoder == nil {
		return gomedia.ErrBadParameter.Withf("codec %q is not found", r.Name)
	} else if encoder.Type() != ff.AVMEDIA_TYPE_AUDIO || encoder.IsEncoder() == false {
		return gomedia.ErrBadParameter.Withf("codec %q is not an audio encoding codec", r.Name)
	}
	r.codec = encoder
	r.opts = optionsForCodec(encoder)

	return r.setPar()
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (r AudioProfile) String() string {
	return types.Stringify(r)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - PROFILE INTERFACE

func (r AudioProfile) Type() CodecType {
	if r.codec == nil {
		return CodecType(ff.AVMEDIA_TYPE_UNKNOWN)
	}
	return CodecType(r.codec.Type())
}

func (r AudioProfile) Codec() *Codec {
	if r.codec == nil {
		return nil
	}
	return NewCodec(r.codec)
}

func (r AudioProfile) Par() *ff.AVCodecParameters {
	return types.Ptr(r.par)
}

func (r AudioProfile) TimeBase() *ff.AVRational {
	if r.timebase.Num() == 0 {
		return nil
	}
	return types.Ptr(r.timebase)
}

func (r AudioProfile) Options() json.RawMessage {
	return r.Opts
}

// Clone returns a copy of the profile, whose codec parameters are its own, so
// that setting an option of either doesn't change the other
func (r *AudioProfile) Clone() (*AudioProfile, error) {
	clone := *r
	clone.par = ff.AVCodecParameters{}
	if err := clone.setPar(); err != nil {
		return nil, err
	}
	return &clone, nil
}

// Release frees the memory which a custom channel layout has, once the profile,
// and what was made with it, such as a writer, aren't used any more
func (r *AudioProfile) Release() {
	r.par.UninitChannelLayout()
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - GET/SET OPTIONS

// Set an audio profile option. If value is nil, the option is removed. The
// profile is unchanged when there's an error.
func (r *AudioProfileMeta) Set(name string, value any) error {
	meta, opts := r.ProfileMetaAudio, r.Opts
	err := r.set(name, value)
	if err != nil {
		r.ProfileMetaAudio, r.Opts = meta, opts
		return errors.Join(err, r.setPar())
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - GET/SET OPTIONS

func (r *AudioProfileMeta) set(name string, value any) error {
	// Check for existing option
	opt, exists := r.opts[name]
	if !exists {
		return gomedia.ErrBadParameter.Withf("option %q is not supported by codec %q", name, r.codec.Name())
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
		case OptionAudioBitrate:
			r.Bitrate = nil
		case OptionAudioProfile:
			if len(r.codec.Profiles()) > 0 {
				r.Profile = nil
			} else {
				delete(opts, privateProfile)
			}
		case OptionSampleRate:
			r.SampleRate = nil
		case OptionSampleFormat:
			r.SampleFormat = nil
		case OptionChannelLayout:
			r.ChannelLayout = nil
		default:
			delete(opts, name)
		}
	} else if value, err := opt.Validate(value); err != nil {
		return err
	} else {
		// Set the option value
		switch name {
		case OptionAudioBitrate:
			r.Bitrate, err = optionUint(name, value, math.MaxInt64)
		case OptionAudioProfile:
			// Codecs that expose "profile" only as their own private string
			// option (rather than the generic AVCodecParameters.profile
			// field) don't declare anything in codec.Profiles() — for
			// those, defer to the codec's own option dict instead of the
			// dedicated numeric field.
			if len(r.codec.Profiles()) > 0 {
				r.Profile, err = optionString(name, value)
			} else {
				opts[privateProfile] = value
			}
		case OptionSampleRate:
			r.SampleRate, err = optionUint(name, value, math.MaxInt32)
		case OptionSampleFormat:
			r.SampleFormat, err = optionString(name, value)
		case OptionChannelLayout:
			r.ChannelLayout, err = optionString(name, value)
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

func (r *AudioProfileMeta) setPar() error {
	// Check for codec
	if r.codec == nil {
		return gomedia.ErrInternalError.With("codec is not set")
	}

	// Start again, so an option which is removed has no value
	r.par.UninitChannelLayout()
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

	// Sample Format
	if samplefmt := types.Value(r.SampleFormat); samplefmt != "" {
		if samplefmt_ := ff.AVUtil_get_sample_fmt(samplefmt); samplefmt_ == ff.AV_SAMPLE_FMT_NONE {
			return gomedia.ErrBadParameter.Withf("unknown sample format %q", samplefmt)
		} else {
			r.par.SetSampleFormat(samplefmt_)
		}
	}

	// Channel layout
	var ch ff.AVChannelLayout
	if channellayout := types.Value(r.ChannelLayout); channellayout != "" {
		if err := ff.AVUtil_channel_layout_from_string(&ch, channellayout); err != nil {
			return gomedia.ErrBadParameter.Withf("invalid channel layout %q: %w", channellayout, err)
		}
		defer ff.AVUtil_channel_layout_uninit(&ch)
		if err := r.par.SetChannelLayout(ch); err != nil {
			return err
		}
	}

	// Sample rate
	if samplerate := types.Value(r.SampleRate); samplerate > 0 {
		r.par.SetSampleRate(int(samplerate))
		r.timebase = ff.AVUtil_rational(1, int(samplerate))
	}

	// Return success
	return nil
}
