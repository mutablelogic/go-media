package player

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Opt is an option for New
type Opt func(*opts) error

type opts struct {
	title      string
	volume     float64
	fullscreen bool
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// WithTitle sets the title of the window
func WithTitle(title string) Opt {
	return func(o *opts) error {
		o.title = title
		return nil
	}
}

// WithVolume sets the volume to start with, as SetVolume does
func WithVolume(volume float64) Opt {
	return func(o *opts) error {
		o.volume = volume
		return checkVolume(volume)
	}
}

// WithFullscreen starts with the window filling the display
func WithFullscreen() Opt {
	return func(o *opts) error {
		o.fullscreen = true
		return nil
	}
}
