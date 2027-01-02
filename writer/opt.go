package writer

import (
	"reflect"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

type opts struct {
	streams  map[int]profile.Profile
	metadata []gomedia.Metadata
	device   *hardware.Device
}

type Opt func(o *opts) error

//////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func (o *opts) apply(opts ...Opt) error {
	o.streams = make(map[int]profile.Profile, len(opts))
	for _, optFunc := range opts {
		if err := optFunc(o); err != nil {
			return err
		}
	}
	return nil
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Append metadata to the output file, such as a reader's, or that which
// gomedia.NewMetadata returns: tags, artwork and chapters. The last tag with a
// key is the one which is written. Artwork is an error for a format which can't have
// it: see profile.Output's SupportsArtwork.
func WithMetadata(meta ...gomedia.Metadata) Opt {
	return func(o *opts) error {
		o.metadata = append(o.metadata, meta...)
		return nil
	}
}

// Append stream profile to the output file. If the stream index is 0, the next
// available stream index will be used.
func WithProfile(stream int, profile profile.Profile) Opt {
	return func(o *opts) error {
		if stream < 0 {
			return gomedia.ErrBadParameter.Withf("stream index must be non-negative")
		} else if stream == 0 {
			for stream = 0; ; stream++ {
				if _, exists := o.streams[stream]; !exists {
					break
				}
			}
		}
		if isNil(profile) {
			return gomedia.ErrBadParameter.Withf("profile must be non-nil")
		}
		if _, exists := o.streams[stream]; exists {
			return gomedia.ErrBadParameter.Withf("stream %d already has a profile", stream)
		}
		o.streams[stream] = profile
		return nil
	}
}

// WithHardware sets the device which hardware encoders use, as the writer's SetHardware
// does: video which is decoded on the same device isn't copied to memory to be encoded.
func WithHardware(device *hardware.Device) Opt {
	return func(o *opts) error {
		if device == nil {
			return gomedia.ErrBadParameter.With("missing device")
		}
		o.device = device
		return nil
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// isNil returns true for a profile which is nil, or a nil pointer to one, whose
// methods can't be called
func isNil(p profile.Profile) bool {
	v := reflect.ValueOf(p)
	return !v.IsValid() || (v.Kind() == reflect.Pointer && v.IsNil())
}
