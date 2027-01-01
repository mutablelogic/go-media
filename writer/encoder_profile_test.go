package writer_test

import (
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A codec profile is set by the same option, whether FFmpeg has a list of them for the
// encoder, or it's an option of its own
func Test_Encoder_CodecProfile(t *testing.T) {
	for name, value := range map[string]string{"libx264": "high", "libx265": "main", "prores_ks": "standard"} {
		if ff.AVCodec_find_encoder_by_name(name) == nil {
			continue
		}
		p, err := profile.NewVideoProfile(name)
		require.NoError(t, err)
		for option, value := range map[string]any{profile.OptionWidth: 256, profile.OptionHeight: 256, profile.OptionFrameRate: 25.0, profile.OptionVideoProfile: value} {
			require.NoError(t, p.Set(option, value), name)
		}
		if name == "prores_ks" {
			require.NoError(t, p.Set(profile.OptionPixelFormat, "yuv422p10le"))
		}
		e, err := writer.NewEncoder(func(*ff.AVPacket) error { return nil })
		require.NoError(t, err)
		defer e.Close()
		assert.NoError(t, e.CheckEncoder(p), name)
		require.NoError(t, p.Set(profile.OptionVideoProfile, nil))
		assert.Contains(t, []string{"", "{}"}, string(p.Options()))
	}
}
