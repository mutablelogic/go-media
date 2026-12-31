package hardware

import (
	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

var (
	Preferred = preferred
	Missing   = missing
)

// Describe returns what describe does, for lines which FFmpeg logged
func Describe(messages ...string) (string, bool) {
	var lines []ff.AVLogLine
	for _, message := range messages {
		lines = append(lines, ff.AVLogLine{Level: ff.AV_LOG_VERBOSE, Message: message})
	}
	return describe(lines)
}
