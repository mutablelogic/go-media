package log_test

import (
	"log/slog"
	"testing"

	// Packages
	log "github.com/mutablelogic/go-media/log"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
)

func TestSetLevel(t *testing.T) {
	defer ff.AVUtil_log_set_level(ff.AVUtil_log_get_level())
	for level, want := range map[slog.Level]ff.AVLog{
		slog.LevelDebug: ff.AV_LOG_DEBUG, slog.LevelInfo: ff.AV_LOG_INFO, slog.LevelWarn: ff.AV_LOG_WARNING,
		slog.LevelError: ff.AV_LOG_ERROR, slog.LevelError + 1: ff.AV_LOG_QUIET,
	} {
		log.SetLevel(level)
		assert.Equal(t, want, ff.AVUtil_log_get_level(), level)
	}
}
