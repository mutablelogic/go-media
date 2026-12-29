package graph

import (
	"testing"
	"unsafe"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// An error with what FFmpeg logged is still FFmpeg's error
func Test_logError(t *testing.T) {
	i, err := newInstance("a", "scale")
	require.NoError(t, err)
	defer i.close()
	for name, fn := range map[string]func(func() error) error{"logged": logged, "reported": reported} {
		var cause error
		err := fn(func() error {
			cause = ff.AVUtil_opt_set(unsafe.Pointer(i.ctx), "sws_dither", "missing", ff.AV_OPT_SEARCH_CHILDREN)
			return cause
		})
		require.Error(t, cause, name)
		assert.NotEqual(t, cause.Error(), err.Error(), name)
		assert.ErrorIs(t, err, cause, name)
		var code ff.AVError
		assert.ErrorAs(t, err, &code, name)
	}
	assert.NoError(t, reported(func() error { return nil }))
}
