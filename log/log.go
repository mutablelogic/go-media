// Package log sets how much FFmpeg logs, which is to standard error. Errors which
// go-media returns don't depend on it.
package log

import (
	"log/slog"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

// SetLevel sets the least level which FFmpeg logs, for the whole process, which is
// slog.LevelInfo until then. A level above slog.LevelError logs nothing.
func SetLevel(level slog.Level) {
	ff.AVUtil_log_set_level(ffmpegLevel(level))
}

func ffmpegLevel(level slog.Level) ff.AVLog {
	switch {
	case level > slog.LevelError:
		return ff.AV_LOG_QUIET
	case level > slog.LevelWarn:
		return ff.AV_LOG_ERROR
	case level > slog.LevelInfo:
		return ff.AV_LOG_WARNING
	case level > slog.LevelDebug:
		return ff.AV_LOG_INFO
	default:
		return ff.AV_LOG_DEBUG
	}
}
