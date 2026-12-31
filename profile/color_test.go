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

func TestVideoProfile_Color(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionColorSpace, "bt2020nc"))
	require.NoError(t, p.Set(profile.OptionColorRange, "tv"))
	require.NoError(t, p.Set(profile.OptionColorPrimaries, "bt2020"))
	require.NoError(t, p.Set(profile.OptionColorTransfer, "smpte2084"))

	require.NoError(t, p.Set(profile.OptionChromaLocation, "topleft"))
	require.NoError(t, p.Set(profile.OptionMasteringDisplay, "L(10000000,50)"))
	require.NoError(t, p.Set(profile.OptionContentLight, "1000,400"))

	data, err := json.Marshal(p)
	require.NoError(t, err)
	var decoded profile.VideoProfile
	require.NoError(t, json.Unmarshal(data, &decoded))
	clone, err := p.Clone()
	require.NoError(t, err)
	for name, p := range map[string]*profile.VideoProfile{"set": p, "decoded": &decoded, "clone": clone} {
		assert.Equal(t, ff.AVCOL_SPC_BT2020_NCL, p.Par().ColorSpace(), name)
		assert.Equal(t, ff.AVCOL_RANGE_MPEG, p.Par().ColorRange(), name)
		assert.Equal(t, ff.AVCOL_PRI_BT2020, p.Par().ColorPrimaries(), name)
		assert.Equal(t, ff.AVCOL_TRC_SMPTE2084, p.Par().ColorTransfer(), name)
		assert.Equal(t, "topleft", ff.AVUtil_chroma_location_name(p.Par().ChromaLocation()), name)
		assert.Equal(t, "L(10000000,50)", *p.MasteringDisplay, name)
		assert.Equal(t, "1000,400", *p.ContentLight, name)
	}

	// A name which there isn't changes nothing, and nil removes one
	for _, name := range []string{profile.OptionColorSpace, profile.OptionColorRange, profile.OptionColorPrimaries, profile.OptionColorTransfer,
		profile.OptionChromaLocation, profile.OptionMasteringDisplay, profile.OptionContentLight} {
		assert.Error(t, p.Set(name, "nothing"), name)
	}
	assert.Equal(t, ff.AVCOL_SPC_BT2020_NCL, p.Par().ColorSpace())
	require.NoError(t, p.Set(profile.OptionColorSpace, nil))
	assert.Nil(t, p.ColorSpace)
	assert.Equal(t, ff.AVCOL_SPC_UNSPECIFIED, p.Par().ColorSpace())
	assert.Equal(t, ff.AVCOL_PRI_BT2020, p.Par().ColorPrimaries())
}

// A codec's own options don't have the names of the ones which are for all
func TestVideoOptions_Unique(t *testing.T) {
	for _, codec := range profile.ListCodecs(profile.CodecListRequest{}) {
		seen := make(map[string]bool)
		for _, opt := range profile.OptionsForCodec(codec.Context()) {
			if seen[opt.Name] && len(opt.Name) > 6 && opt.Name[:6] == "color_" {
				t.Errorf("%s has two of %q", codec.Name, opt.Name)
			}
			seen[opt.Name] = true
		}
	}
}

// FFmpeg's own values aren't numbered with the standard ones
func TestVideoProfile_ColorExtended(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	primaries, transfer := ff.AVUtil_color_primaries_name(256), ff.AVUtil_color_transfer_name(256)
	if ff.AVUtil_version() < 60<<16|26<<8 {
		t.Skip("FFmpeg 8.0 has no names for its own values")
	}
	require.NotEmpty(t, primaries)
	require.NotEmpty(t, transfer)
	require.NoError(t, p.Set(profile.OptionColorPrimaries, primaries))
	require.NoError(t, p.Set(profile.OptionColorTransfer, transfer))
	assert.EqualValues(t, 256, p.Par().ColorPrimaries())
	assert.EqualValues(t, 256, p.Par().ColorTransfer())
}
