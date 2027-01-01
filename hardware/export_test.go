package hardware

import (
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

var (
	PreferredFor = preferred
	Missing      = missing

	FramesError = framesError
)

// Describe returns what describe does, for lines which FFmpeg logged
func Describe(messages ...string) (string, bool) {
	var lines []ff.AVLogLine
	for _, message := range messages {
		lines = append(lines, ff.AVLogLine{Level: ff.AV_LOG_VERBOSE, Message: message})
	}
	return describe(lines)
}

// First and List search devices there aren't, whose type's other indexes fail to open
func First(t []Type, devices ...Info) (Info, error) {
	device, err := first(t, fake(devices))
	if err != nil {
		return Info{}, err
	}
	return device.Info(), nil
}

func List(t []Type, devices ...Info) []Info {
	return list(t, fake(devices))
}

func fake(devices []Info) openFunc {
	return func(t Type, name string, _ ...Opt) (*Device, error) {
		i := slices.IndexFunc(devices, func(info Info) bool { return info.Type == t && info.Device == name })
		if i < 0 {
			return nil, gomedia.ErrNotFound.Withf("no %v device %q", t, name)
		}
		if missing(devices[i]) {
			return nil, openError(devices[i], errMissing, nil)
		}
		return &Device{info: devices[i]}, nil
	}
}

// OpenError returns the error for a device, when FFmpeg logged some lines
func OpenError(info Info, err error, lines ...ff.AVLogLine) error {
	return openError(info, err, lines)
}
