package frame

import (
	"testing"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// VideoToolbox gets the colors and the shape of pixels from the frame which it copies, so a
// padded one has them too
func TestHardware_Pad(t *testing.T) {
	f, err := NewVideoFrame(1)
	require.NoError(t, err)
	defer f.Close()
	f.SetPixFmt(ff.AV_PIX_FMT_NV12)
	f.SetWidth(64)
	f.SetHeight(32)
	f.SetPts(7)
	f.SetSampleAspectRatio(ff.AVUtil_rational(4, 3))
	f.SetColorspace(ff.AVCOL_SPC_BT709)
	f.SetColorRange(ff.AVCOL_RANGE_JPEG)
	require.NoError(t, f.AllocateBuffers())
	got, err := f.pad(128, 64)
	require.NoError(t, err)
	defer got.Close()
	assert.Equal(t, 128, got.Width())
	assert.Equal(t, 64, got.Height())
	assert.Equal(t, int64(7), got.Pts())
	assert.Equal(t, f.SampleAspectRatio(), got.SampleAspectRatio())
	assert.Equal(t, ff.AVCOL_SPC_BT709, got.Colorspace())
	assert.Equal(t, ff.AVCOL_RANGE_JPEG, got.ColorRange())
}
