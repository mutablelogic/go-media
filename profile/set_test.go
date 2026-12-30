package profile_test

import (
	"math"
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A profile is unchanged by an option which can't be set, and one which is
// removed has no value
func TestVideoProfile_SetError(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	for name, value := range map[string]any{
		profile.OptionWidth: uint64(64), profile.OptionHeight: uint64(48), profile.OptionPixelFormat: "yuv420p",
		profile.OptionFrameRate: float64(25), profile.OptionSampleAspectRatio: "4/3", profile.OptionVideoBitrate: uint64(1000),
		profile.OptionColorSpace: "bt709", "mpeg_quant": 1,
	} {
		require.NoError(t, p.Set(name, value), name)
	}
	before := p.String()
	for name, value := range map[string]any{
		profile.OptionPixelFormat: "nothing", profile.OptionSampleAspectRatio: "nothing", profile.OptionColorSpace: "nothing",
		profile.OptionWidth: "nothing", "nothing": 1,
	} {
		assert.Error(t, p.Set(name, value), name)
		assert.Equal(t, before, p.String(), name)
		assert.Equal(t, ff.AV_PIX_FMT_YUV420P, p.Par().PixelFormat(), name)
		assert.Equal(t, 64, p.Par().Width(), name)
		assert.Equal(t, ff.AVCOL_SPC_BT709, p.Par().ColorSpace(), name)
		assert.NotNil(t, p.TimeBase(), name)
	}
	for _, name := range []string{profile.OptionWidth, profile.OptionVideoBitrate, profile.OptionFrameRate} {
		require.NoError(t, p.Set(name, nil), name)
	}
	assert.Zero(t, p.Par().Width())
	assert.Zero(t, p.Par().BitRate())
	assert.Nil(t, p.TimeBase())
	assert.Equal(t, 48, p.Par().Height())
}

func TestAudioProfile_SetError(t *testing.T) {
	p, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	defer p.Release()

	// A layout which has memory of its own
	require.NoError(t, p.Set(profile.OptionChannelLayout, "2 channels (FR+FL)"))
	require.NoError(t, p.Set(profile.OptionSampleRate, uint64(48000)))
	before := p.String()
	for name, value := range map[string]any{
		profile.OptionChannelLayout: "nothing", profile.OptionSampleFormat: "nothing", profile.OptionAudioProfile: "nothing",
	} {
		assert.Error(t, p.Set(name, value), name)
		assert.Equal(t, before, p.String(), name)
		layout := p.Par().ChannelLayout()
		assert.Equal(t, 2, layout.NumChannels(), name)
		assert.Equal(t, 48000, p.Par().SampleRate(), name)
	}
	require.NoError(t, p.Set(profile.OptionSampleRate, nil))
	assert.Zero(t, p.Par().SampleRate())
	assert.Nil(t, p.TimeBase())
}

// Numbers are of any type, and a value of the wrong type is an error
func TestProfile_SetTypes(t *testing.T) {
	video, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	defer audio.Release()

	for _, value := range []any{64, int32(64), int64(64), uint(64), uint64(64), float32(64), float64(64)} {
		require.NoError(t, video.Set(profile.OptionWidth, value), "%T", value)
		assert.Equal(t, 64, video.Par().Width(), "%T", value)
		require.NoError(t, video.Set(profile.OptionVideoBitrate, value), "%T", value)
		assert.EqualValues(t, 64, video.Par().BitRate(), "%T", value)
		require.NoError(t, video.Set(profile.OptionFrameRate, value), "%T", value)
		assert.Equal(t, ff.AVUtil_rational(1, 64), *video.TimeBase(), "%T", value)
		require.NoError(t, audio.Set(profile.OptionAudioBitrate, value), "%T", value)
		assert.EqualValues(t, 64, audio.Par().BitRate(), "%T", value)
	}
	require.NoError(t, audio.Set(profile.OptionSampleRate, 48000))
	assert.Equal(t, 48000, audio.Par().SampleRate())

	for _, value := range []any{-1, 1.5, math.NaN(), math.Inf(1), "64", true, []int{64}} {
		assert.Error(t, video.Set(profile.OptionWidth, value), "%v", value)
		assert.Error(t, video.Set(profile.OptionVideoBitrate, value), "%v", value)
		assert.Error(t, audio.Set(profile.OptionAudioBitrate, value), "%v", value)
		assert.Error(t, audio.Set(profile.OptionSampleRate, value), "%v", value)
	}

	// A number which is too large isn't another number
	for _, value := range []any{uint64(1<<32 + 64), int64(1 << 31), uint64(math.MaxUint64)} {
		assert.Error(t, video.Set(profile.OptionWidth, value), "%v", value)
		assert.Error(t, video.Set(profile.OptionHeight, value), "%v", value)
		assert.Error(t, audio.Set(profile.OptionSampleRate, value), "%v", value)
	}
	for _, value := range []any{int64(math.MaxInt64), uint64(1 << 63), uint64(math.MaxUint64)} {
		assert.Error(t, video.Set(profile.OptionVideoBitrate, value), "%v", value)
		assert.Error(t, audio.Set(profile.OptionAudioBitrate, value), "%v", value)
	}
	for _, value := range []any{-25, 0, -0.5, math.NaN(), math.Inf(1), "25", true} {
		assert.Error(t, video.Set(profile.OptionFrameRate, value), "%v", value)
	}
	assert.Equal(t, ff.AVUtil_rational(1, 64), *video.TimeBase())
	for _, name := range []string{
		profile.OptionPixelFormat, profile.OptionSampleAspectRatio, profile.OptionColorSpace, profile.OptionVideoProfile,
	} {
		assert.Error(t, video.Set(name, 1000), name)
	}
	for _, name := range []string{profile.OptionSampleFormat, profile.OptionChannelLayout, profile.OptionAudioProfile} {
		assert.Error(t, audio.Set(name, 1000), name)
	}
	assert.Equal(t, 64, video.Par().Width())
	assert.Equal(t, 48000, audio.Par().SampleRate())
}
