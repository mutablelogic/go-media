package writer

import (
	"errors"
	"fmt"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// chosen is the profile of an encoder which was chosen, and why others weren't
type chosen struct {
	profile *profile.VideoProfile
	reason  error
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Chosen returns the profile of the encoder which was chosen for a stream, with the type
// of its device and which one it is, or "none" for software. It's nil when the stream's
// profile had only one encoder. The error is why those which were tried before it couldn't
// be used, if any.
func (e *Encoder) Chosen(streamID int) (*profile.VideoProfile, error) {
	e.RLock()
	defer e.RUnlock()
	c := e.chosen[streamID]
	return c.profile, c.reason
}

// Encoders returns the profiles of the encoders which a profile's is chosen from, in the
// order they're tried: those of the type of the device of SetHardware are first
func (e *Encoder) Encoders(p *profile.VideoProfile) ([]*profile.VideoProfile, error) {
	e.RLock()
	defer e.RUnlock()
	return e.encoders(p)
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (e *Encoder) encoders(p *profile.VideoProfile) ([]*profile.VideoProfile, error) {
	if e.device == nil {
		return p.Encoders()
	}
	return p.Encoders(e.device.Type())
}

// addChosen adds the first of a profile's encoders which opens. An error of the profile's
// own, such as an option which the encoder doesn't have, isn't a reason to try the next.
func (e *Encoder) addChosen(streamID int, p *profile.VideoProfile, flags []ff.AVCodecFlag) error {
	profiles, err := e.encoders(p)
	if err != nil {
		return err
	}
	var failed []error
	for _, p := range profiles {
		device, err := e.addWith(streamID, p, flags)
		if err == nil {
			p.Device = device
			e.chosen[streamID] = chosen{profile: p, reason: errors.Join(failed...)}
			return nil
		}
		err = fmt.Errorf("%s with %s: %w", p.Name, p.Hardware, err)
		if errors.Is(err, gomedia.ErrBadParameter) {
			return err
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// addWith adds a profile with one encoder, and returns the name of the device it's on
func (e *Encoder) addWith(streamID int, p *profile.VideoProfile, flags []ff.AVCodecFlag) (string, error) {
	device, closeDevice, err := e.deviceFor(p)
	if err != nil {
		return "", err
	}
	defer closeDevice() // The encoder keeps it open
	name := ""
	if device != nil {
		name = device.Info().Device
	}
	return name, e.add(streamID, p, device, flags)
}

// deviceFor returns the device for a profile with one encoder, or nil for software, and a
// function to close it. It's the one of SetHardware when that's the type, and the name if
// there is one, or another which is opened.
func (e *Encoder) deviceFor(p *profile.VideoProfile) (*hardware.Device, func() error, error) {
	keep := func() error { return nil }
	switch p.Hardware {
	case "":
		return e.device, keep, nil
	case profile.HardwareNone:
		return nil, keep, nil
	}
	var t hardware.Type
	if err := t.UnmarshalText([]byte(p.Hardware)); err != nil {
		return nil, nil, err
	}
	if e.device != nil && e.device.Type() == t && (p.Device == "" || p.Device == e.device.Info().Device) {
		return e.device, keep, nil
	}
	var device *hardware.Device
	var err error
	if p.Device == "" {
		device, err = hardware.Default(t)
	} else {
		device, err = hardware.Open(t, p.Device)
	}
	if err != nil {
		return nil, nil, err
	}
	return device, device.Close, nil
}

// chooses returns whether a profile's encoder is chosen from some
func chooses(p profile.Profile) bool {
	v, ok := p.(*profile.VideoProfile)
	return ok && v != nil && v.Chooses()
}
