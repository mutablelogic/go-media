package writer

import (
	"fmt"
	"math"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// sine returns samples of a tone
func sine(rate, n int) []int16 {
	samples := make([]int16, n)
	for i := range samples {
		samples[i] = int16(10000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
	}
	return samples
}

// resample converts samples, which arrive in frames of a size, and flushes
func resample(t *testing.T, r *Resampler, rate int, samples []int16, size int, layout string) []int16 {
	t.Helper()
	var result []int16
	emit := func(f frame.Frame) error {
		audio := f.(*frame.AudioFrame)
		assert.EqualValues(t, len(result), audio.Pts())
		if audio.SampleFormat() == ff.AVUtil_get_sample_fmt("flt") {
			for _, v := range audio.Float32(0)[:audio.NumSamples()] {
				result = append(result, int16(v*32768))
			}
		} else {
			result = append(result, audio.Int16(0)[:audio.NumSamples()]...)
		}
		return nil
	}
	for len(samples) > 0 {
		n := min(size, len(samples))
		src := newS16MonoFrame(t, 0, rate, samples[:n])
		var ch ff.AVChannelLayout
		require.NoError(t, ff.AVUtil_channel_layout_from_string(&ch, layout))
		require.NoError(t, src.SetChannelLayout(ch))
		require.NoError(t, r.Process(src, emit))
		require.NoError(t, src.Close())
		samples = samples[n:]
	}
	require.NoError(t, r.Process(nil, emit))
	return result
}

// The samples are those of the input, at the times they're at, however it's
// divided into frames
func TestAudioResampler_Rate(t *testing.T) {
	for _, rates := range [][2]int{{44100, 16000}, {48000, 44100}, {16000, 48000}, {16000, 8000}} {
		for _, frameSize := range []int{0, 1024} {
			for _, size := range []int{47, 1024, 1152, 44100} {
				for _, layout := range []string{"mono", "1 channels"} {
					t.Run(fmt.Sprint(rates, frameSize, size, layout), func(t *testing.T) {
						// Samples of the source's format, and another
						format := "s16"
						if size == 1024 {
							format = "flt"
						}
						par := audioCodecParameters(t, format, rates[1], layout)
						r, err := NewResampler(par, frameSize, ff.AVRational{})
						require.NoError(t, err)
						defer r.Close()
						got := resample(t, r, rates[0], sine(rates[0], rates[0]), size, layout)
						want := sine(rates[1], rates[1])
						require.InDelta(t, len(want), len(got), 1)

						// The filter has no samples from before the start or after the end
						for i := 100; i < len(want)-100; i++ {
							require.InDelta(t, want[i], got[i], 30, "sample %d", i)
						}
					})
				}
			}
		}
	}
}

// The end of one source isn't lost, or put after the next, when the next needs
// no conversion
func TestAudioResampler_Rate_SourceChange(t *testing.T) {
	r, err := NewResampler(audioCodecParameters(t, "s16", 16000, "mono"), 0, ff.AVRational{})
	require.NoError(t, err)
	defer r.Close()
	var got []int16
	emit := func(f frame.Frame) error {
		audio := f.(*frame.AudioFrame)
		got = append(got, audio.Int16(0)[:audio.NumSamples()]...)
		return nil
	}
	silence := make([]int16, 1000)
	first, second := newS16MonoFrame(t, 0, 48000, sine(48000, 48000)), newS16MonoFrame(t, 0, 16000, silence)
	defer first.Close()
	defer second.Close()
	require.NoError(t, r.Process(first, emit))
	require.NoError(t, r.Process(second, emit))
	require.NoError(t, r.Process(nil, emit))
	require.InDelta(t, 17000, len(got), 1)
	assert.Equal(t, silence, got[len(got)-1000:])
}
