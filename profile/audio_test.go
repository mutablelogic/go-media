package profile_test

import (
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

func TestNewAudioProfile_Print(t *testing.T) {
	codecs := []string{"aac", "libmp3lame", "flac", "opus", "pcm_s16le"}

	for _, candidate := range codecs {
		if ff.AVCodec_find_encoder_by_name(candidate) == nil {
			continue
		}
		p, err := profile.NewAudioProfile(candidate)
		if err != nil {
			t.Fatalf("NewAudioProfile(%q): %v", candidate, err)
		}
		if p == nil {
			t.Fatalf("NewAudioProfile(%q): nil profile", candidate)
		}

		options := profile.OptionsForCodec(ff.AVCodec_find_encoder_by_name(candidate))
		t.Logf("codec=%s profile=%s options=%v", candidate, p.String(), options)
	}

}

func TestAudioProfileOptionsValidate(t *testing.T) {
	_, err := profile.NewAudioProfile("aac")
	if err != nil {
		t.Fatalf("NewAudioProfile(%q): %v", "aac", err)
	}

	var coder *profile.Option
	var ms *profile.Option
	options := profile.OptionsForCodec(ff.AVCodec_find_encoder_by_name("aac"))
	for i := range options {
		switch options[i].Name {
		case "aac_coder":
			coder = &options[i]
		case "aac_ms":
			ms = &options[i]
		}
	}
	if coder == nil {
		t.Skip("aac_coder option not available")
	}
	if ms == nil {
		t.Skip("aac_ms option not available")
	}

	if _, err := coder.Validate("fast"); err != nil {
		t.Fatalf("Validate(fast): %v", err)
	}

	if _, err := coder.Validate("invalid"); err == nil {
		t.Fatal("expected enum validation error for invalid aac_coder value")
	}

	if _, err := ms.Validate(true); err != nil {
		t.Fatalf("Validate(true): %v", err)
	}

	if _, err := ms.Validate("true"); err == nil {
		t.Fatal("expected type validation error for string boolean value")
	}
}

// FFmpeg's native aac encoder declares no static AVCodec.profiles list and
// no private "profile" AVOption of its own, so "profile" isn't a real,
// discoverable option for it at all — Set() should reject it rather than
// silently accepting a value the codec can never act on.
func TestAudioProfile_Set_Profile_Unsupported(t *testing.T) {
	p, err := profile.NewAudioProfile("aac")
	if err != nil {
		t.Fatalf("NewAudioProfile(aac): %v", err)
	}

	options := profile.OptionsForCodec(ff.AVCodec_find_encoder_by_name("aac"))
	for _, opt := range options {
		if opt.Name == profile.OptionAudioProfile {
			t.Skip("aac encoder now declares a profile option; this codec no longer demonstrates the unsupported case")
		}
	}

	if err := p.Set(profile.OptionAudioProfile, "LC"); err == nil {
		t.Fatal("Set(profile): expected error for codec with no profile concept")
	}
}

// libmp3lame has neither a static profile list nor a private "profile"
// option, so the synthetic option must not be injected for it — confirming
// the fix for codecs that have no concept of "profile" at all.
func TestOptionsForCodec_NoProfileOption_Audio(t *testing.T) {
	codec := ff.AVCodec_find_encoder_by_name("libmp3lame")
	if codec == nil {
		t.Skip("libmp3lame encoder not available")
	}
	for _, opt := range profile.OptionsForCodec(codec) {
		if opt.Name == profile.OptionAudioProfile {
			t.Fatalf("OptionsForCodec(libmp3lame): unexpected %q option for a codec with no profile concept", profile.OptionAudioProfile)
		}
	}
}

func TestAudioProfile_Set_Bitrate(t *testing.T) {
	p, err := profile.NewAudioProfile("aac")
	if err != nil {
		t.Fatalf("NewAudioProfile(aac): %v", err)
	}

	if err := p.Set(profile.OptionAudioBitrate, uint64(128000)); err != nil {
		t.Fatalf("Set(bitrate): %v", err)
	}
	if got := p.Par().BitRate(); got != 128000 {
		t.Fatalf("Par().BitRate() = %d, want 128000", got)
	}
}

func TestAudioProfile_Release(t *testing.T) {
	p, err := profile.NewAudioProfile("aac")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Set(profile.OptionChannelLayout, "2 channels (FR+FL)"); err != nil {
		t.Fatal(err)
	}
	clone, err := p.Clone()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		clone.Release()
		layout := clone.Par().ChannelLayout()
		if got := layout.NumChannels(); got != 0 {
			t.Errorf("expected no channels, got %d", got)
		}
	}
	layout := p.Par().ChannelLayout()
	if name, err := ff.AVUtil_channel_layout_describe(&layout); err != nil || name != "2 channels (FR+FL)" {
		t.Errorf("the original changed to %q: %v", name, err)
	}
	p.Release()
}
