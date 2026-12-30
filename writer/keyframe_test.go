package writer_test

import (
	"path/filepath"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func TestEncode_KeyframeInterval(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	assert.Error(t, p.Set(profile.OptionKeyframeInterval, -1))
	require.NoError(t, p.Set(profile.OptionKeyframeInterval, 5))
	require.NoError(t, p.Set(profile.OptionWidth, 64))
	require.NoError(t, p.Set(profile.OptionHeight, 64))
	require.NoError(t, p.Set(profile.OptionPixelFormat, "yuv420p"))
	require.NoError(t, p.Set(profile.OptionFrameRate, 25))

	path := filepath.Join(t.TempDir(), "a.mp4")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("mp4"), writer.WithProfile(0, p))
	require.NoError(t, err)
	for i := range 20 {
		f, err := frame.NewVideoFrame(0)
		require.NoError(t, err)
		f.SetPixFmt(ff.AVUtil_get_pix_fmt("yuv420p"))
		f.SetWidth(64)
		f.SetHeight(64)
		require.NoError(t, f.AllocateBuffers())
		for plane := range 3 {
			clear(f.Bytes(plane))
		}
		f.SetPts(int64(i))
		f.SetTimeBase(ff.AVUtil_rational(1, 25))
		err = w.Encode(f)
		f.Close()
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())

	var keys []int
	n := 0
	require.NoError(t, open(t, path).Decode(t.Context(), func(p *reader.Packet) error {
		if p.Flags()&ff.AV_PKT_FLAG_KEY != 0 {
			keys = append(keys, n)
		}
		n++
		return nil
	}, nil))
	assert.Equal(t, []int{0, 5, 10, 15}, keys)
}
