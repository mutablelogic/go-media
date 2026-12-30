package writer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

func tempPath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(t.TempDir(), name)
}

func audioStream(t *testing.T) *profile.AudioProfile {
	t.Helper()
	p, err := profile.NewAudioProfile("aac")
	if err != nil {
		t.Fatalf("NewAudioProfile(aac): %v", err)
	}
	if err := p.Set(profile.OptionSampleRate, uint64(44100)); err != nil {
		t.Fatalf("Set(sample_rate): %v", err)
	}
	if err := p.Set(profile.OptionSampleFormat, "fltp"); err != nil {
		t.Fatalf("Set(sample_format): %v", err)
	}
	if err := p.Set(profile.OptionChannelLayout, "stereo"); err != nil {
		t.Fatalf("Set(channel_layout): %v", err)
	}
	return p
}

// subtitleStream returns an "ass" subtitle profile
func subtitleStream(t *testing.T) *profile.SubtitleProfile {
	t.Helper()
	p, err := profile.NewSubtitleProfile("ass")
	if err != nil {
		t.Skipf("ass encoder not available: %v", err)
	}
	return p
}

func TestCreate(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	w, err := writer.Create(t.Context(), tempPath(t, "out.mp4"), output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if w == nil {
		t.Fatal("Create: nil writer")
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCreate_NilURL(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	if _, err := writer.Create(t.Context(), "", output, writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("Create: expected error for nil URL")
	}
}

func TestCreate_NilOutput(t *testing.T) {
	if _, err := writer.Create(t.Context(), tempPath(t, "out.mp4"), nil, writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("Create: expected error for nil output")
	}
}

func TestCreate_NilContext(t *testing.T) {
	// An Output constructed directly (rather than via OutputWithName/URL/Type)
	// has no resolved *ff.AVOutputFormat, and Create should reject it rather
	// than dereferencing a nil context.
	output := new(profile.Output)

	if _, err := writer.Create(t.Context(), tempPath(t, "out.mp4"), output, writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("Create: expected error for output with nil context")
	}
}

// A writer can be made before its streams are known: nothing is written until
// it's opened with them
func TestCreate_NoStreams(t *testing.T) {
	output := profile.OutputWithName("mp4")
	path := tempPath(t, "out.mp4")
	w, err := writer.Create(t.Context(), path, output)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(w.Streams()) != 0 || w.Output() != output {
		t.Fatalf("Create: streams %v, output %v", w.Streams(), w.Output())
	}
	f := silentFrame(t, 3, 1024)
	defer f.Close()
	if err := w.Encode(f); err == nil {
		t.Fatal("Encode: expected error before Open")
	}
	for _, streams := range []map[int]profile.Profile{nil, {-1: audioStream(t)}, {0: nil}, {0: new(profile.VideoProfile)}, {0: new(profile.AudioProfile)}} {
		if err := w.Open(t.Context(), streams); err == nil {
			t.Fatalf("Open: expected error for %v", streams)
		}
	}

	// The stream's id isn't its index in the output
	if err := w.Open(t.Context(), map[int]profile.Profile{3: audioStream(t)}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := w.Open(t.Context(), map[int]profile.Profile{4: audioStream(t)}); err == nil {
		t.Fatal("Open: expected error for a writer with streams")
	}
	if err := w.Encode(f); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	r, err := reader.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if n := len(r.Streams()); n != 1 {
		t.Fatalf("streams = %d, want 1", n)
	}

	// Closed without being opened
	w, err = writer.Create(t.Context(), tempPath(t, "none.mp4"), output)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := w.Open(t.Context(), map[int]profile.Profile{0: audioStream(t)}); err == nil {
		t.Fatal("Open: expected error for a closed writer")
	}
}

func TestCreate_OutputOpts(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}
	output.Opts = json.RawMessage(`{"movflags":"faststart"}`)

	path := tempPath(t, "out.mp4")
	w, err := writer.Create(t.Context(), path, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("expected non-empty output file")
	}
}

func TestCreate_OutputOpts_Invalid(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}
	output.Opts = json.RawMessage(`{"not_a_real_mp4_option":"x"}`)

	if _, err := writer.Create(t.Context(), tempPath(t, "out.mp4"), output, writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("Create: expected error for unrecognized output option")
	}
}

func TestNewWriter(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	path := filepath.Join(t.TempDir(), "out.mp4")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("os.Create: %v", err)
	}
	defer f.Close()

	w, err := writer.NewWriter(f, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	if w == nil {
		t.Fatal("NewWriter: nil writer")
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("expected non-empty output file")
	}
}

func TestNewWriter_Unnamed(t *testing.T) {
	// seekBuffer implements io.WriteSeeker but not gomedia.NamedWriter, so
	// NewWriter must fall back to an empty filename hint rather than panic.
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	var buf seekBuffer
	w, err := writer.NewWriter(&buf, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if buf.Len() == 0 {
		t.Fatal("expected non-empty output buffer")
	}
}

func TestNewWriter_NilWriter(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	if _, err := writer.NewWriter(nil, output, writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("NewWriter: expected error for nil writer")
	}
}

func TestNewWriter_NilOutput(t *testing.T) {
	var buf bytes.Buffer
	if _, err := writer.NewWriter(&buf, nil, writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("NewWriter: expected error for nil output")
	}
}

func TestNewWriter_NoStreams(t *testing.T) {
	var buf bytes.Buffer
	w, err := writer.NewWriter(&buf, profile.OutputWithName("matroska"))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("NewWriter: wrote %d bytes before Open", buf.Len())
	}
	if err := w.Open(t.Context(), map[int]profile.Profile{0: audioStream(t)}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if buf.Len() == 0 {
		t.Fatal("expected the header to be written")
	}
}

// The sample aspect ratio is in the container, and read from it
func TestWriter_SampleAspectRatio(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{
		profile.OptionWidth:             uint64(64),
		profile.OptionHeight:            uint64(48),
		profile.OptionPixelFormat:       "yuv420p",
		profile.OptionFrameRate:         float64(25),
		profile.OptionSampleAspectRatio: "4:3",
	} {
		if err := p.Set(name, value); err != nil {
			t.Fatalf("Set(%s): %v", name, err)
		}
	}
	for _, format := range []string{"mp4", "matroska"} {
		path := tempPath(t, "out."+format)
		w, err := writer.Create(t.Context(), path, profile.OutputWithName(format), writer.WithProfile(0, p))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		f, err := frame.NewVideoFrame(0)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.FromImage(image.NewGray(image.Rect(0, 0, 64, 48))); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(w.Encode(f), w.Close(), f.Close()); err != nil {
			t.Fatal(err)
		}
		r, err := reader.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		if sar := r.SampleAspectRatio(0); sar.Num() != 4 || sar.Den() != 3 {
			t.Errorf("%s: sample aspect ratio %v, want 4:3", format, sar)
		}
		r.Close()
	}
}

func TestNewWriter_EncodeFrame(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	var buf seekBuffer
	w, err := writer.NewWriter(&buf, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	numSamples := w.FrameSize(0)
	if numSamples == 0 {
		numSamples = 1024
	}

	for i := 0; i < 10; i++ {
		frame := silentFrame(t, 0, numSamples)
		frame.SetPts(int64(i * numSamples))

		if err := w.Encode(frame); err != nil {
			frame.Close()
			t.Fatalf("Encode: %v", err)
		}
		frame.Close()
	}

	if err := w.Flush(0); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if buf.Len() == 0 {
		t.Fatal("expected non-empty output buffer")
	}
}

func TestWriter_EncodeFrame(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	// Encode() with no packets muxed would still leave a minimal valid
	// header+trailer, so compare against that baseline to confirm frames
	// actually contributed real packet data, not just a bigger header.
	baselinePath := tempPath(t, "baseline.mp4")
	baseline, err := writer.Create(t.Context(), baselinePath, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("Create (baseline): %v", err)
	}
	if err := baseline.Close(); err != nil {
		t.Fatalf("Close (baseline): %v", err)
	}
	baselineInfo, err := os.Stat(baselinePath)
	if err != nil {
		t.Fatalf("Stat (baseline): %v", err)
	}

	path := tempPath(t, "out.mp4")
	w, err := writer.Create(t.Context(), path, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	numSamples := w.FrameSize(0)
	if numSamples == 0 {
		numSamples = 1024
	}

	for i := 0; i < 10; i++ {
		frame := silentFrame(t, 0, numSamples)
		frame.SetPts(int64(i * numSamples))

		if err := w.Encode(frame); err != nil {
			frame.Close()
			t.Fatalf("Encode: %v", err)
		}
		frame.Close()
	}

	if err := w.Flush(0); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() <= baselineInfo.Size() {
		t.Fatalf("expected encoded output (%d bytes) to be larger than an empty baseline (%d bytes)", info.Size(), baselineInfo.Size())
	}
}

// Every other Encode test feeds silentFrame, which already matches
// audioStream's aac profile (fltp stereo @ 44.1kHz) exactly - so they only
// ever exercise the resampler's fast pass-through path. This one feeds a
// deliberately mismatched format (s16 mono @ 8kHz, in irregular chunk
// sizes) to prove Writer.Encode actually resamples via the stream's
// resampler, end to end, rather than just wiring it in unused.
func TestWriter_EncodeFrame_Resampled(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	var buf seekBuffer
	w, err := writer.NewWriter(&buf, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	for i := 0; i < 10; i++ {
		f := mismatchedFrame(t, 0, 512)
		if err := w.Encode(f); err != nil {
			f.Close()
			t.Fatalf("Encode: %v", err)
		}
		f.Close()
	}

	if err := w.Flush(0); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if buf.Len() == 0 {
		t.Fatal("expected non-empty output buffer")
	}
}

func TestClose_Idempotent(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	w, err := writer.Create(t.Context(), tempPath(t, "out.mp4"), output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close (first): %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close (second): %v", err)
	}
}

// Regression test for Close's safety-net flush: every other Encode test
// calls Flush(0) explicitly before Close, so none of them actually exercise
// Close's own flush loop. This one relies on Close alone to drain the
// resampler's pending partial chunk and the codec's own buffered packets -
// this exact path previously deadlocked (Close held its lock across a
// Flush call whose packets loop back through the same lock via
// writePacket), so this also guards against that regressing.
func TestWriter_Close_FlushesWithoutExplicitFlush(t *testing.T) {
	output := profile.OutputWithName("mp4")
	if output == nil {
		t.Fatal("OutputWithName(mp4): nil output")
	}

	var buf seekBuffer
	w, err := writer.NewWriter(&buf, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	// Mismatched, irregular-sized chunks - guarantees the resampler has a
	// partial chunk still pending when Close is called.
	for i := 0; i < 10; i++ {
		f := mismatchedFrame(t, 0, 512)
		if err := w.Encode(f); err != nil {
			f.Close()
			t.Fatalf("Encode: %v", err)
		}
		f.Close()
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if buf.Len() == 0 {
		t.Fatal("expected non-empty output buffer")
	}
}

// Regression test: packets were muxed in the codec's timebase (1/25 for 25fps
// video), but mp4 changes the stream's timebase to 1/12800 when it writes the
// header, so two seconds of video came out as a few milliseconds. And frames
// had no duration, so the last packet had none, and mp4 ended the stream
// before it, so only 49 of 50 frames could be read
func TestWriter_VideoTimestamps(t *testing.T) {
	p, err := profile.NewVideoProfile("mpeg4")
	if err != nil {
		t.Fatalf("NewVideoProfile(mpeg4): %v", err)
	}
	for name, value := range map[string]any{
		profile.OptionWidth:       uint64(64),
		profile.OptionHeight:      uint64(48),
		profile.OptionPixelFormat: "yuv420p",
		profile.OptionFrameRate:   float64(25),
	} {
		if err := p.Set(name, value); err != nil {
			t.Fatalf("Set(%s): %v", name, err)
		}
	}

	// Write two seconds of 25fps video
	path := tempPath(t, "out.mp4")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("mp4"), writer.WithProfile(0, p))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	f, err := frame.NewVideoFrame(0)
	if err != nil {
		t.Fatalf("NewVideoFrame: %v", err)
	}
	defer f.Close()
	img := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range 50 {
		for j := range img.Pix {
			img.Pix[j] = uint8(i + j)
		}
		if err := f.FromImage(img); err != nil {
			t.Fatalf("FromImage: %v", err)
		}
		if err := w.Encode(f); err != nil {
			t.Fatalf("Encode: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// It's about two seconds long, with a frame every 40ms from the start
	r, err := reader.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if d := r.Duration(); d != 2*time.Second {
		t.Errorf("Duration: got %v, want 2s", d)
	}
	tb := *r.Streams()[0].TimeBase()
	var times []time.Duration
	if err := r.Decode(context.Background(), func(packet *ff.AVPacket) error {
		times = append(times, time.Duration(ff.AVUtil_rational_rescale_q(packet.Pts(), tb, ff.AVUtil_rational(1, int(time.Second)))))
		return nil
	}, nil); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(times) != 50 {
		t.Fatalf("got %d packets, want 50", len(times))
	}
	for i, ts := range times {
		if want := time.Duration(i) * 40 * time.Millisecond; ts != want {
			t.Fatalf("packet %d: got %v, want %v", i, ts, want)
		}
	}
}

func TestWriter_Streams(t *testing.T) {
	audio := audioStream(t)
	w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"), writer.WithProfile(3, audio))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	defer w.Close()
	streams := w.Streams()
	if len(streams) != 1 || streams[3] != profile.Profile(audio) {
		t.Fatalf("Streams: got %v", streams)
	}

	// It's a copy
	delete(streams, 3)
	if len(w.Streams()) != 1 {
		t.Fatal("Streams: the writer's streams were changed")
	}
}

// Without streams, a file which exists is unchanged until they're known
func TestCreate_ExistingFile(t *testing.T) {
	path := tempPath(t, "out.mp4")
	if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, open := range []bool{false, true} {
		w, err := writer.Create(t.Context(), path, profile.OutputWithName("mp4"))
		if err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "before" {
			t.Errorf("the file changed: %v", err)
		}
		if open {
			if err := w.Open(t.Context(), map[int]profile.Profile{0: audioStream(t)}); err != nil {
				t.Error(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Error(err)
		}
		if data, err := os.ReadFile(path); err != nil || (string(data) == "before") == open {
			t.Errorf("open=%v: unexpected file: %v", open, err)
		}
	}
}

// A path is used as it is, and a "file" URL is for the path it has
func TestCreate_Names(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	root := dir
	if !strings.HasPrefix(root, "/") {
		root = "/" + root // A Windows drive
	}
	escaped := (&url.URL{Scheme: "file", Path: root + "/a b%#.mp4"}).String()
	for name, test := range map[string]struct{ from, want string }{
		"path":        {filepath.Join(dir, "a b%20#.mp4"), "a b%20#.mp4"},
		"url":         {escaped, "a b%#.mp4"},
		"upper case":  {"FILE://" + root + "/upper.mp4", "upper.mp4"},
		"no slashes":  {"file:" + dir + "/a%20b#1.mp4", "a%20b#1.mp4"},
		"with a host": {"file://localhost" + root + "/host.mp4", "host.mp4"},
	} {
		w, err := writer.Create(t.Context(), test.from, profile.OutputWithName("mp4"), writer.WithProfile(0, audioStream(t)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if err := w.Close(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, test.want)); err != nil {
			t.Errorf("%s: %v", name, err)
		}

		// A reader opens the same name
		r, err := reader.Open(t.Context(), test.from)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		r.Close()
	}
	for _, name := range []string{"file:///%zz.mp4", "file://" + root + "/take#2.mp4", "file://" + root + "/take?.mp4"} {
		if _, err := writer.Create(t.Context(), name, profile.OutputWithName("mp4")); !errors.Is(err, gomedia.ErrBadParameter) {
			t.Errorf("%s: expected a bad parameter, got %v", name, err)
		}
		if _, err := reader.Open(t.Context(), name); !errors.Is(err, gomedia.ErrBadParameter) {
			t.Errorf("%s: expected a bad parameter, got %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "take")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected no file for a name with a fragment, got %v", err)
	}
}

func TestOpen_Errors(t *testing.T) {
	output := profile.OutputWithName("mp4")
	w, err := writer.Create(t.Context(), tempPath(t, "out.mp4"), output)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for name, p := range map[string]profile.Profile{
		"nil":            nil,
		"nil audio":      (*profile.AudioProfile)(nil),
		"nil video":      (*profile.VideoProfile)(nil),
		"without codecs": new(profile.VideoProfile),
	} {
		if err := w.Open(t.Context(), map[int]profile.Profile{0: p}); !errors.Is(err, gomedia.ErrBadParameter) {
			t.Errorf("%s: expected a bad parameter, got %v", name, err)
		}
	}
	if w.Closed() {
		t.Error("a profile which isn't valid closed the writer")
	}

	// A file which can't be opened
	for _, path := range []string{filepath.Join(t.TempDir(), "missing", "out.mp4"), t.TempDir()} {
		other, err := writer.Create(t.Context(), path, output)
		if err != nil {
			t.Fatal(err)
		}
		if err := other.Open(t.Context(), map[int]profile.Profile{0: audioStream(t)}); err == nil {
			t.Errorf("%q: expected an error", path)
		}
		if !other.Closed() {
			t.Errorf("%q: expected the writer to be closed", path)
		}
	}
}

// A writer doesn't keep the io.Writer, which may hold its whole output
func TestNewWriter_CloseReleases(t *testing.T) {
	released := make(chan struct{})
	func() {
		buf := new(bytes.Buffer)
		runtime.AddCleanup(buf, func(ch chan struct{}) { close(ch) }, released)
		w, err := writer.NewWriter(buf, profile.OutputWithName("matroska"), writer.WithProfile(0, audioStream(t)))
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	for range 100 {
		runtime.GC()
		select {
		case <-released:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Error("the io.Writer is still held after Close")
}

// waiting is a reader which has no data until it's released
type waiting struct {
	reading, release chan struct{}
}

func (r waiting) Read([]byte) (int, error) {
	select {
	case r.reading <- struct{}{}:
	default:
	}
	<-r.release
	return 0, io.EOF
}

// Closing a writer doesn't wait for a reader which is waiting for its input
func TestClose_OtherReader(t *testing.T) {
	r := waiting{make(chan struct{}, 1), make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if r, err := reader.NewReader(r); err == nil {
			r.Close()
		}
	}()
	<-r.reading
	closed := make(chan error, 1)
	go func() {
		w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"))
		if err == nil {
			err = w.Close()
		}
		closed <- err
	}()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the writer is waiting for the reader")
	}
	close(r.release)
	<-done
}

// A writer is closed as it's opened, more than once
func TestOpen_Concurrent(t *testing.T) {
	for range 20 {
		w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"))
		if err != nil {
			t.Fatal(err)
		}
		streams := map[int]profile.Profile{0: audioStream(t)}
		var wg sync.WaitGroup
		for _, fn := range []func(){
			func() { _ = w.Open(t.Context(), streams) },
			func() { _ = w.Open(t.Context(), streams) },
			func() { _ = w.Streams() },
			func() { _ = w.Close() },
		} {
			wg.Go(fn)
		}
		wg.Wait()
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	}
}
