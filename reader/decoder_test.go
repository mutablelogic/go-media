package reader_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

func TestNewDecoder_NilFn(t *testing.T) {
	if _, err := reader.NewDecoder(nil); err == nil {
		t.Fatal("NewDecoder: expected error for nil callback function")
	}
}

func TestDecoder_Add_Duplicate(t *testing.T) {
	d, err := reader.NewDecoder(func(frame.Frame) error { return nil })
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}

	if err := d.Add(0); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := d.Add(0); err == nil {
		t.Fatal("Add: expected error for duplicate stream index")
	}
}

func TestReader_Decode_WithDecoder(t *testing.T) {
	r, err := reader.Open(t.Context(), sampleFilePath(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	var frames int
	d, err := reader.NewDecoder(func(f frame.Frame) error {
		if f.Stream() != 0 {
			t.Fatalf("frame Stream() = %d, want 0", f.Stream())
		}
		af, ok := f.(*frame.AudioFrame)
		if !ok {
			t.Fatalf("frame type = %T, want *frame.AudioFrame", f)
		}
		if af.NumSamples() == 0 {
			t.Fatal("frame NumSamples() = 0, want > 0")
		}
		frames++
		return nil
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := d.Add(0); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := r.Decode(context.Background(), nil, d); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if frames == 0 {
		t.Fatal("expected at least one decoded frame")
	}
}

// The packetfn must see every packet regardless of which streams a Decoder
// has registered - only frame decoding is gated by Decoder.Add.
func TestReader_Decode_PacketFnSeesDiscardedStream(t *testing.T) {
	r, err := reader.Open(t.Context(), sampleFilePath(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	var frames int
	d, err := reader.NewDecoder(func(frame.Frame) error {
		frames++
		return nil
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	// Deliberately not calling d.Add(0): stream 0 is discarded from frame
	// decoding, but packetfn must still see its packets.

	var packets int
	packetfn := func(*ff.AVPacket) error {
		packets++
		return nil
	}

	if err := r.Decode(context.Background(), packetfn, d); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if packets == 0 {
		t.Fatal("expected packetfn to see packets even though the stream was discarded from decoding")
	}
	if frames != 0 {
		t.Fatalf("expected 0 decoded frames for a discarded stream, got %d", frames)
	}
}

// Regression test: a FrameFn returning io.EOF must stop Decode early
// without an error, matching PacketFn's contract.
func TestReader_Decode_FrameFn_EOF(t *testing.T) {
	r, err := reader.Open(t.Context(), sampleFilePath(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	var frames int
	d, err := reader.NewDecoder(func(frame.Frame) error {
		frames++
		return io.EOF
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := d.Add(0); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := r.Decode(context.Background(), nil, d); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if frames != 1 {
		t.Fatalf("expected exactly 1 frame before stopping, got %d", frames)
	}
}

// A FrameFn returning io.EOF for a frame which the decoder only returns
// once it's flushed, at the end of the stream, also stops Decode without
// an error.
func TestReader_Decode_FrameFn_EOF_Flush(t *testing.T) {
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	// Count the frames, then stop at the last. Frame threading holds frames
	// back, so the last ones are only returned once the decoder is flushed
	var frames, n int
	d, err := reader.NewDecoder(func(frame.Frame) error {
		frames++
		return nil
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := d.Add(0, "threads=4", "thread_type=frame"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := r.Decode(context.Background(), nil, d); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := r.Seek(t.Context(), 0, 0); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	d, err = reader.NewDecoder(func(frame.Frame) error {
		if n++; n == frames {
			return io.EOF
		}
		return nil
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := d.Add(0, "threads=4", "thread_type=frame"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := r.Decode(context.Background(), nil, d); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if n != frames {
		t.Fatalf("expected %d frames, got %d", frames, n)
	}
}

// End-to-end: encode a subtitle with writer.Encoder into a real container,
// then decode it back with reader.Decoder. FFmpeg handles subtitles via a
// completely separate legacy API on both the encode and decode sides, so
// this is the one path that actually proves the two ends agree - unit
// tests against either side alone can't catch a mismatch between them.
//
// Of the sampled text subtitle codecs (ass, srt, mov_text, webvtt), only
// "ass" opens cleanly against this build of libavcodec (see
// sys/ffmpeg80's subtitle encode tests), so "ass" is used here.
func TestReader_Decode_Subtitle_RoundTrip(t *testing.T) {
	sub, err := profile.NewSubtitleProfile("ass")
	if err != nil {
		t.Skipf("ass encoder not available: %v", err)
	}

	output := profile.OutputWithName("matroska")
	if output == nil {
		t.Fatal("OutputWithName(matroska): nil output")
	}

	path := filepath.Join(t.TempDir(), "sub.mkv")
	w, err := writer.Create(t.Context(), path, output, writer.WithProfile(0, sub))
	if err != nil {
		t.Fatalf("writer.Create: %v", err)
	}

	// The dialogue field is the ASS event's own comma-separated payload
	// (ReadOrder,Layer,Style,Name,MarginL,MarginR,MarginV,Effect,Text) -
	// see SetASS's docs - which round-trips verbatim through encode/mux/
	// demux/decode, so that's what's asserted below rather than just the
	// trailing "Hello world" text field.
	const dialogue = "0,0,Default,,0,0,0,,Hello world"

	subData := ff.NewSubtitle(0)
	if err := subData.SetASS(dialogue, 0, 1000); err != nil {
		t.Fatalf("SetASS: %v", err)
	}
	sf := frame.NewSubtitleFrame(0, subData)
	if err := w.Encode(sf); err != nil {
		sf.Close()
		t.Fatalf("Encode: %v", err)
	}
	sf.Close()

	if err := w.Close(); err != nil {
		t.Fatalf("Close (writer): %v", err)
	}

	r, err := reader.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()

	var frames int
	var gotText string
	d, err := reader.NewDecoder(func(f frame.Frame) error {
		sf, ok := f.(*frame.SubtitleFrame)
		if !ok {
			t.Fatalf("frame type = %T, want *frame.SubtitleFrame", f)
		}
		frames++
		if rects := sf.Rects(); len(rects) > 0 {
			gotText = rects[0].Text()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := d.Add(0); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if err := r.Decode(context.Background(), nil, d); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if frames == 0 {
		t.Fatal("expected at least one decoded subtitle")
	}
	if gotText != dialogue {
		t.Fatalf("decoded subtitle text = %q, want %q", gotText, dialogue)
	}
}

// Codec options are passed to the codec, and one it doesn't recognise, or
// which isn't key=value, is an error
func TestDecoder_CodecOptions(t *testing.T) {
	for opt, ok := range map[string]bool{
		"skip_frame=nokey":   true,
		"skip_frame=nokye":   false,
		"not_an_option=true": false,
		"skip_frame":         false,
	} {
		r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
		if err != nil {
			t.Fatal(err)
		}
		var frames int
		d, err := reader.NewDecoder(func(frame.Frame) error {
			frames++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Add(0, opt); err != nil {
			t.Fatal(err)
		}
		err = r.Decode(context.Background(), nil, d)
		r.Close()
		if ok && (err != nil || frames == 0) {
			t.Errorf("%q: got %v and %d frames, want frames", opt, err, frames)
		} else if !ok && err == nil {
			t.Errorf("%q: got no error", opt)
		}
	}
}

// A packet which the decoder rejects as invalid data, such as padding after
// the last frame of an mp3, which some podcast hosts add, is skipped, as the
// ffmpeg command does, rather than failing the decode, so every frame is
// still decoded
func TestReader_Decode_InvalidPacket(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "etc", "test", "sample.mp3"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	decode := func(t *testing.T, data []byte) int {
		t.Helper()
		path := filepath.Join(t.TempDir(), "sample.mp3")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		r, err := reader.Open(t.Context(), path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer r.Close()
		var samples int
		d, err := reader.NewDecoder(func(f frame.Frame) error {
			samples += f.(*frame.AudioFrame).NumSamples()
			return nil
		})
		if err != nil {
			t.Fatalf("NewDecoder: %v", err)
		}
		if err := d.Add(0); err != nil {
			t.Fatalf("Add: %v", err)
		}
		if err := r.Decode(context.Background(), nil, d); err != nil {
			t.Fatalf("Decode: %v", err)
		}
		return samples
	}

	want := decode(t, data)
	if want == 0 {
		t.Fatal("expected samples from the sample")
	}
	padded := append(bytes.Clone(data), bytes.Repeat([]byte("0"), 703)...)
	if got := decode(t, padded); got < want {
		t.Fatalf("decoded %d samples with padding, want at least %d", got, want)
	}
}

func TestReader_CheckDecoder(t *testing.T) {
	r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for stream := range r.Streams() {
		if err := r.CheckDecoder(stream); err != nil {
			t.Errorf("stream %d: %v", stream, err)
		}
	}
	if !r.HasStartTime(0) || r.HasStartTime(99) {
		t.Error("expected a start time for the first stream only")
	}
	if err := r.CheckDecoder(99); err == nil {
		t.Error("expected an error for a stream which isn't there")
	}
	r.Close()
	if err := r.CheckDecoder(0); err == nil {
		t.Error("expected an error when it's closed")
	}
}

// A stream which is removed while it's read isn't decoded any more, and the
// others are
func TestDecoder_Remove(t *testing.T) {
	count := func(remove bool) (video, audio int) {
		r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var decoder *reader.Decoder
		decoder, err = reader.NewDecoder(func(f frame.Frame) error {
			if _, ok := f.(*frame.VideoFrame); !ok {
				audio++
			} else if video++; remove {
				decoder.Remove(f.Stream())
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for stream := range r.Streams() {
			if err := decoder.Add(stream); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Decode(context.Background(), nil, decoder); err != nil {
			t.Fatal(err)
		}
		return video, audio
	}
	allVideo, allAudio := count(false)
	video, audio := count(true)
	if audio != allAudio || audio == 0 {
		t.Errorf("expected %d audio frames, got %d", allAudio, audio)
	}

	// The packet which gave the first may give more
	if video == 0 || video > allVideo/10 {
		t.Errorf("expected few of %d video frames, got %d", allVideo, video)
	}
}
