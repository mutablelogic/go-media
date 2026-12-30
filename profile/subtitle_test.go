package profile_test

import (
	"strings"
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

func TestNewSubtitleProfile_Print(t *testing.T) {
	codecs := []string{"srt", "ass", "webvtt", "mov_text"}

	for _, candidate := range codecs {
		if ff.AVCodec_find_encoder_by_name(candidate) == nil {
			continue
		}
		p, err := profile.NewSubtitleProfile(candidate)
		if err != nil {
			t.Fatalf("NewSubtitleProfile(%q): %v", candidate, err)
		}
		if p == nil {
			t.Fatalf("NewSubtitleProfile(%q): nil profile", candidate)
		}

		options := profile.OptionsForCodec(ff.AVCodec_find_encoder_by_name(candidate))
		t.Logf("codec=%s profile=%s options=%v", candidate, p.String(), options)
	}
}

func TestNewSubtitleProfile_NotFound(t *testing.T) {
	if _, err := profile.NewSubtitleProfile("does-not-exist"); err == nil {
		t.Fatal("NewSubtitleProfile: expected error for unknown codec")
	}
}

func TestNewSubtitleProfile_NotSubtitle(t *testing.T) {
	// aac is an audio codec, not a subtitle one
	if _, err := profile.NewSubtitleProfile("aac"); err == nil {
		t.Fatal("NewSubtitleProfile: expected error for non-subtitle codec")
	}
}

func TestSubtitleProfile_TimeBase(t *testing.T) {
	p, err := profile.NewSubtitleProfile("srt")
	if err != nil {
		t.Skipf("srt encoder not available: %v", err)
	}
	if tb := p.TimeBase(); tb != nil {
		t.Fatalf("TimeBase() = %v, want nil (subtitles have no rate field to derive one from)", tb)
	}
}

// mov_text declares its own private "height" option (frame height, usually
// video height) — a codec-specific knob, not a universal field, so it must
// flow through Options() like any other private option.
func TestSubtitleProfile_Set_CodecSpecificOption(t *testing.T) {
	p, err := profile.NewSubtitleProfile("mov_text")
	if err != nil {
		t.Skipf("mov_text encoder not available: %v", err)
	}

	if err := p.Set("height", uint64(1080)); err != nil {
		t.Fatalf("Set(height): %v", err)
	}
	if !strings.Contains(string(p.Options()), "1080") {
		t.Fatalf("Options() = %s, want it to contain the height value", p.Options())
	}
}

func TestSubtitleProfile_Set_UnsupportedOption(t *testing.T) {
	p, err := profile.NewSubtitleProfile("srt")
	if err != nil {
		t.Skipf("srt encoder not available: %v", err)
	}

	if err := p.Set("not_a_real_option", "x"); err == nil {
		t.Fatal("Set: expected error for unsupported option")
	}
}

// No sampled subtitle codec declares a static profile list, and subtitles
// have no other universal option — confirm the synthetic option machinery
// used for audio/video doesn't leak a "profile" (or any other phantom)
// option into subtitle codecs that don't support it.
func TestOptionsForCodec_NoProfileOption_Subtitle(t *testing.T) {
	codec := ff.AVCodec_find_encoder_by_name("srt")
	if codec == nil {
		t.Skip("srt encoder not available")
	}
	for _, opt := range profile.OptionsForCodec(codec) {
		if opt.Name == profile.OptionAudioProfile || opt.Name == profile.OptionVideoProfile {
			t.Fatalf("OptionsForCodec(srt): unexpected %q option for a codec with no profile concept", opt.Name)
		}
	}
}
