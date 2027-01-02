package profile_test

import (
	"encoding/json"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// hasEncoder skips a test when an encoder isn't built in
func hasEncoder(t *testing.T, name string) {
	t.Helper()
	if ff.AVCodec_find_encoder_by_name(name) == nil {
		t.Skip("there's no", name)
	}
}

func videoProfile(t *testing.T, data string) *profile.VideoProfile {
	t.Helper()
	var p profile.VideoProfile
	require.NoError(t, json.Unmarshal([]byte(data), &p))
	return &p
}

// encoderNames returns the encoder and hardware of each profile
func encoderNames(profiles []*profile.VideoProfile) (result [][2]string) {
	for _, p := range profiles {
		result = append(result, [2]string{p.Name, p.Hardware})
	}
	return result
}

// What to encode as, rather than an encoder, is a profile whose encoder is chosen
func Test_Hardware_Family(t *testing.T) {
	hasEncoder(t, "libx264")
	data := `{"codec":"h264","hardware":"auto","video_bitrate":4000000,"video_profile":"high","width":640,"height":360,"frame_rate":25,
		"options":{"g":50,"libx264":{"preset":"fast","crf":23},"h264_nvenc":{"preset":"p4"},"h264_videotoolbox":{"realtime":true}}}`
	p := videoProfile(t, data)
	assert.True(t, p.Chooses())
	assert.Equal(t, profile.Video, p.Type())
	assert.Equal(t, ff.AV_CODEC_ID_H264, p.Par().CodecID())
	assert.Equal(t, 640, p.Par().Width())
	codec := p.Codec()
	require.NotNil(t, codec)
	assert.Equal(t, "h264", codec.Name)
	assert.Nil(t, codec.Context())
	got, err := json.Marshal(p)
	require.NoError(t, err)
	assert.JSONEq(t, data, string(got))

	// Each type of device there can be on the platform, in order, and then software
	var want [][2]string
	for _, typ := range hardware.Preferred() {
		for _, codec := range hardware.Encoders(ff.AV_CODEC_ID_H264, typ) {
			want = append(want, [2]string{codec.Name(), typ.String()})
		}
	}
	encoders, err := p.Encoders()
	require.NoError(t, err)
	assert.Equal(t, append(want, [2]string{"libx264", "none"}), encoderNames(encoders))
	for _, p := range encoders {
		assert.Equal(t, 640, p.Par().Width())
		assert.EqualValues(t, 4000000, p.Par().BitRate())
		switch p.Name {
		case "libx264":
			assert.JSONEq(t, `{"g":50,"preset":"fast","crf":23,"profile":"high"}`, string(p.Options()))
		case "h264_nvenc":
			assert.JSONEq(t, `{"g":50,"preset":"p4","profile":"high"}`, string(p.Options()))
		case "h264_videotoolbox":
			assert.JSONEq(t, `{"g":50,"realtime":true,"profile":"high"}`, string(p.Options()))
		}

		// Each is one encoder, which is the same when it's read again
		data, err := json.Marshal(p)
		require.NoError(t, err)
		again, err := videoProfile(t, string(data)).Encoders()
		require.NoError(t, err)
		require.Len(t, again, 1)
		assert.JSONEq(t, string(data), again[0].String())
	}

	// The type of a device which is given is first
	if types := hardware.Preferred(); len(types) > 1 {
		last := types[len(types)-1]
		encoders, err := p.Encoders(last)
		require.NoError(t, err)
		if len(hardware.Encoders(ff.AV_CODEC_ID_H264, last)) > 0 {
			assert.Equal(t, last.String(), encoders[0].Hardware)
		}
	}

	// Also when it isn't otherwise tried
	for _, typ := range hardware.Types() {
		encoders, err := p.Encoders(typ)
		require.NoError(t, err)
		if codecs := hardware.Encoders(ff.AV_CODEC_ID_H264, typ); len(codecs) > 0 {
			assert.Equal(t, [2]string{codecs[0].Name(), typ.String()}, encoderNames(encoders)[0])
		}
	}

	// A copy is its own
	clone, err := p.Clone()
	require.NoError(t, err)
	require.NoError(t, clone.Set(profile.OptionHardware, profile.HardwareNone))
	require.NoError(t, clone.SetFor("libx264", "preset", "slow"))
	got, err = json.Marshal(p)
	require.NoError(t, err)
	assert.JSONEq(t, data, string(got))
	encoders, err = clone.Encoders()
	require.NoError(t, err)
	require.Len(t, encoders, 1)
	assert.JSONEq(t, `{"g":50,"preset":"slow","crf":23,"profile":"high"}`, string(encoders[0].Options()))
}

func Test_Hardware_Software(t *testing.T) {
	hasEncoder(t, "libx264")
	for _, data := range []string{`{"codec":"h264"}`, `{"codec":"h264","hardware":"none"}`, `{"codec":"libx264","hardware":"none","options":{"preset":"fast"}}`} {
		encoders, err := videoProfile(t, data).Encoders()
		require.NoError(t, err)
		assert.Equal(t, [][2]string{{"libx264", "none"}}, encoderNames(encoders), data)
	}

	// An encoder by itself is as it was
	p := videoProfile(t, `{"codec":"libx264","options":{"preset":"fast"}}`)
	assert.False(t, p.Chooses())
	encoders, err := p.Encoders()
	require.NoError(t, err)
	require.Len(t, encoders, 1)
	assert.Same(t, p, encoders[0])
	assert.ErrorIs(t, p.SetFor("libx264", "preset", "slow"), gomedia.ErrBadParameter)

	// With hardware, its own options are still its own, and it's the one in software
	p = videoProfile(t, `{"codec":"libx264","hardware":"auto","options":{"preset":"fast","g":10}}`)
	encoders, err = p.Encoders()
	require.NoError(t, err)
	for _, p := range encoders {
		if p.Name == "libx264" {
			assert.JSONEq(t, `{"preset":"fast","g":10}`, string(p.Options()))
		} else {
			assert.JSONEq(t, `{"g":10}`, string(p.Options()), p.Name)
		}
	}
	assert.Equal(t, "libx264", encoders[len(encoders)-1].Name)
}

// A hardware encoder which is named is the only one for a device
func Test_Hardware_Named(t *testing.T) {
	name, typ := "", hardware.Type(0)
	for _, t := range hardware.Preferred() {
		if codecs := hardware.Encoders(ff.AV_CODEC_ID_H264, t); len(codecs) > 0 {
			name, typ = codecs[0].Name(), t
			break
		}
	}
	if name == "" {
		t.Skip("there's no hardware encoder")
	}
	assert.False(t, videoProfile(t, `{"codec":"`+name+`"}`).Chooses())

	// FFmpeg may not be built with one in software
	_, err := videoProfile(t, `{"codec":"h264"}`).Encoders()
	hasSoftware := err == nil
	for data, software := range map[string]bool{
		`{"codec":"` + name + `","device":"1"}`:                       false,
		`{"codec":"` + name + `","hardware":"required","device":"1"}`: false,
		`{"codec":"` + name + `","hardware":"` + typ.String() + `"}`:  false,
		`{"codec":"` + name + `","hardware":"auto"}`:                  hasSoftware,
	} {
		encoders, err := videoProfile(t, data).Encoders()
		require.NoError(t, err)
		assert.Equal(t, [2]string{name, typ.String()}, encoderNames(encoders)[0], data)
		assert.Equal(t, software, encoders[len(encoders)-1].Hardware == profile.HardwareNone, data)
		for _, p := range encoders {
			if p.Hardware != profile.HardwareNone {
				assert.Equal(t, name, p.Name)
			}
		}
	}
	codec, err := profile.GetCodec(name, profile.CodecGetRequest{})
	require.NoError(t, err)
	assert.True(t, codec.IsHardware)
	assert.Contains(t, codec.Hardware, typ)
}

func Test_Hardware_Errors(t *testing.T) {
	hasEncoder(t, "libx264")
	for _, data := range []string{`{"codec":"h264","hardware":"gpu"}`, `{"codec":"h264","hardware":"VAAPI"}`, `{"codec":"h265x"}`, `{"codec":"aac"}`} {
		assert.Error(t, json.Unmarshal([]byte(data), new(profile.VideoProfile)), data)
	}
	for data, want := range map[string]error{
		`{"codec":"h264","options":{"preset":"fast"}}`:          gomedia.ErrBadParameter, // Of which encoder?
		`{"codec":"h264","options":{"mpeg4":{"mpeg_quant":1}}}`: gomedia.ErrBadParameter,
		`{"codec":"h264","device":"1"}`:                         gomedia.ErrBadParameter,
		`{"codec":"h264","hardware":"none","device":"1"}`:       gomedia.ErrBadParameter,
		`{"codec":"mpeg4","hardware":"required"}`:               gomedia.ErrNotFound,
	} {
		_, err := videoProfile(t, data).Encoders()
		assert.ErrorIs(t, err, want, data)
	}

	p, err := profile.NewVideoProfile("h264")
	require.NoError(t, err)
	assert.Error(t, p.Set("preset", "fast"))
	assert.Error(t, p.Set(profile.OptionHardware, "gpu"))
	assert.Error(t, p.Set(profile.OptionHardware, 1))
	assert.Empty(t, p.Hardware)
	assert.Error(t, p.SetFor("libx264", "nothing", 1))
	assert.Error(t, p.SetFor("libx264", profile.OptionWidth, 1))
	assert.Error(t, p.SetFor("mpeg4", "mpeg_quant", 1))
	require.NoError(t, p.SetFor("h264_elsewhere", "anything", 1))
	require.NoError(t, p.SetFor("libx264", "preset", "fast"))
	require.NoError(t, p.SetFor("h264_elsewhere", "anything", nil))
	assert.JSONEq(t, `{"libx264":{"preset":"fast"}}`, string(p.Options()))
	require.NoError(t, p.Set(profile.OptionKeyframeInterval, 10))
	require.NoError(t, p.Set(profile.OptionHardware, "auto"))
	require.NoError(t, p.Set(profile.OptionHardware, nil))
	assert.Empty(t, p.Hardware)
	assert.JSONEq(t, `{"g":10,"libx264":{"preset":"fast"}}`, string(p.Options()))
}

// The codec profile is for each encoder, although it's an option of libx264's own
func Test_Hardware_VideoProfile(t *testing.T) {
	hasEncoder(t, "libx264")
	p, err := profile.NewVideoProfile("libx264")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionVideoProfile, "high"))
	require.NoError(t, p.Set(profile.OptionHardware, profile.HardwareAuto))
	encoders, err := p.Encoders()
	require.NoError(t, err)
	for _, p := range encoders {
		switch p.Name {
		case "libx264", "h264_nvenc", "h264_videotoolbox", "h264_vaapi":
			assert.Contains(t, string(p.Options()), `"profile":"high"`, p.Name)
		}
	}

	// Unless it has its own
	p = videoProfile(t, `{"codec":"h264","video_profile":"high","options":{"libx264":{"profile":"main"}}}`)
	encoders, err = p.Encoders()
	require.NoError(t, err)
	require.Len(t, encoders, 1)
	assert.JSONEq(t, `{"profile":"main"}`, string(encoders[0].Options()))
}

// An encoder which can crash isn't chosen, and can be named
func Test_Hardware_Skipped(t *testing.T) {
	hasEncoder(t, "prores_ks_vulkan")
	id := ff.AVCodec_find_encoder_by_name("prores_ks_vulkan").ID()
	for _, codec := range hardware.Encoders(id, hardware.Vulkan) {
		assert.NotEqual(t, "prores_ks_vulkan", codec.Name())
	}
	encoders, err := videoProfile(t, `{"codec":"prores","hardware":"auto"}`).Encoders(hardware.Vulkan)
	require.NoError(t, err)
	for _, p := range encoders {
		assert.NotEqual(t, "prores_ks_vulkan", p.Name)
	}
	encoders, err = videoProfile(t, `{"codec":"prores_ks_vulkan","hardware":"vulkan"}`).Encoders()
	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"prores_ks_vulkan", "vulkan"}}, encoderNames(encoders))
}

// A pixel format is the one which each encoder has for the same samples
func Test_Hardware_PixelFormat(t *testing.T) {
	hasEncoder(t, "libx264")
	encoders, err := videoProfile(t, `{"codec":"h264","hardware":"auto","pixel_format":"yuv420p"}`).Encoders()
	require.NoError(t, err)
	for _, p := range encoders {
		want := "yuv420p"
		if p.Name == "h264_qsv" {
			want = "nv12"
		}
		assert.Equal(t, want, *p.PixelFormat, p.Name)
	}
}
