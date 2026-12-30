package profile_test

import (
	"encoding/json"
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A color space of zero is RGB, rather than one which isn't set
func TestVideoProfile_ColorSpace(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionWidth, uint64(64)))
	clone, err := p.Clone()
	require.NoError(t, err)

	data, err := json.Marshal(p)
	require.NoError(t, err)
	var decoded profile.VideoProfile
	require.NoError(t, json.Unmarshal(data, &decoded))

	for name, p := range map[string]*profile.VideoProfile{"new": p, "clone": clone, "decoded": &decoded} {
		assert.Equal(t, ff.AVCOL_SPC_UNSPECIFIED, p.Par().ColorSpace(), name)
		assert.Equal(t, ff.AV_PIX_FMT_YUV420P, p.Par().PixelFormat(), name)
		assert.Equal(t, 64, p.Par().Width(), name)
	}
}
