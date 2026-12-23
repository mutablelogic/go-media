package frame_test

import (
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func newAudioFrame(t *testing.T) *frame.AudioFrame {
	t.Helper()
	f, err := frame.NewAudioFrame(0)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	return f
}

func TestAudioFrame_FromFloat32(t *testing.T) {
	f := newAudioFrame(t)

	// Stereo samples, their channels interleaved
	samples := []float32{0.1, -0.1, 0.2, -0.2, 0.3, -0.3}
	require.NoError(t, f.FromFloat32(samples, 16000, 2))
	assert.Equal(t, ff.AV_SAMPLE_FMT_FLT, f.SampleFormat())
	assert.Equal(t, 16000, f.SampleRate())
	assert.Equal(t, 2, f.NumChannels())
	assert.Equal(t, 3, f.NumSamples())
	assert.Equal(t, samples, f.Float32(0)[:len(samples)])
	layout := f.ChannelLayout()
	name, err := ff.AVUtil_channel_layout_describe(&layout)
	require.NoError(t, err)
	assert.Equal(t, "stereo", name)
}

func TestAudioFrame_FromInt16(t *testing.T) {
	f := newAudioFrame(t)
	samples := []int16{1, -1, 32767, -32768}
	require.NoError(t, f.FromInt16(samples, 44100, 1))
	assert.Equal(t, ff.AV_SAMPLE_FMT_S16, f.SampleFormat())
	assert.Equal(t, 44100, f.SampleRate())
	assert.Equal(t, 1, f.NumChannels())
	assert.Equal(t, 4, f.NumSamples())
	assert.Equal(t, samples, f.Int16(0)[:len(samples)])
}

func TestAudioFrame_FromFloat32_Reuse(t *testing.T) {
	f := newAudioFrame(t)
	require.NoError(t, f.FromFloat32([]float32{1, 2, 3, 4}, 16000, 1))
	f.SetTimeBase(ff.AVUtil_rational(1, 16000))
	f.SetPts(1234)

	// The same shape reuses the frame, and keeps its pts and timebase
	require.NoError(t, f.FromFloat32([]float32{5, 6, 7, 8}, 16000, 1))
	assert.Equal(t, []float32{5, 6, 7, 8}, f.Float32(0)[:4])
	assert.Equal(t, int64(1234), f.Pts())
	assert.Equal(t, ff.AVUtil_rational(1, 16000), f.TimeBase())

	// A different shape reallocates it, and keeps them too
	require.NoError(t, f.FromFloat32([]float32{1, 2, 3, 4, 5, 6}, 48000, 2))
	assert.Equal(t, 3, f.NumSamples())
	assert.Equal(t, 2, f.NumChannels())
	assert.Equal(t, 48000, f.SampleRate())
	assert.Equal(t, []float32{1, 2, 3, 4, 5, 6}, f.Float32(0)[:6])
	assert.Equal(t, int64(1234), f.Pts())
	assert.Equal(t, ff.AVUtil_rational(1, 16000), f.TimeBase())

	// And so does a different format
	require.NoError(t, f.FromInt16([]int16{1, 2, 3, 4, 5, 6}, 48000, 2))
	assert.Equal(t, ff.AV_SAMPLE_FMT_S16, f.SampleFormat())
	assert.Equal(t, []int16{1, 2, 3, 4, 5, 6}, f.Int16(0)[:6])
}

func TestAudioFrame_FromFloat32_Shared(t *testing.T) {
	// A frame whose buffer is shared, such as one an encoder still holds,
	// is made writable, so the other reference keeps its samples
	f := newAudioFrame(t)
	require.NoError(t, f.FromFloat32([]float32{1, 2, 3, 4}, 16000, 1))
	other := newAudioFrame(t)
	require.NoError(t, ff.AVUtil_frame_ref(other.AVFrame, f.AVFrame))

	require.NoError(t, f.FromFloat32([]float32{5, 6, 7, 8}, 16000, 1))
	assert.Equal(t, []float32{5, 6, 7, 8}, f.Float32(0)[:4])
	assert.Equal(t, []float32{1, 2, 3, 4}, other.Float32(0)[:4])
}

func TestAudioFrame_FromFloat32_Invalid(t *testing.T) {
	f := newAudioFrame(t)
	assert.Error(t, f.FromFloat32(nil, 16000, 1), "no samples")
	assert.Error(t, f.FromFloat32([]float32{1, 2, 3}, 16000, 2), "not a whole number of frames")
	assert.Error(t, f.FromFloat32([]float32{1}, 0, 1), "no sample rate")
	assert.Error(t, f.FromFloat32([]float32{1}, 16000, 0), "no channels")
	assert.Error(t, f.FromInt16([]int16{1}, -1, 1), "negative sample rate")
}

func TestAudioFrame_FromFloat32_Self(t *testing.T) {
	// Samples which are the frame's own, copied into a smaller frame,
	// aren't freed before they're copied. A large buffer is unmapped when
	// it's freed, so reading it after would fault.
	f := newAudioFrame(t)
	samples := make([]float32, 4<<20)
	for i := range samples {
		samples[i] = float32(i)
	}
	require.NoError(t, f.FromFloat32(samples, 16000, 1))
	require.NoError(t, f.FromFloat32(f.Float32(0)[len(samples)-4:], 16000, 1))
	assert.Equal(t, samples[len(samples)-4:], f.Float32(0)[:4])
}

func TestAudioFrame_FromInt16_Self(t *testing.T) {
	f := newAudioFrame(t)
	samples := make([]int16, 8<<20)
	for i := range samples {
		samples[i] = int16(i)
	}
	require.NoError(t, f.FromInt16(samples, 16000, 2))
	require.NoError(t, f.FromInt16(f.Int16(0)[len(samples)-4:], 16000, 2))
	assert.Equal(t, samples[len(samples)-4:], f.Int16(0)[:4])
}
