package writer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile/schema"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

// seekBuffer is an in-memory io.WriteSeeker, which isn't an io.Reader
type seekBuffer struct {
	data []byte
	pos  int
}

func (b *seekBuffer) Write(p []byte) (int, error) {
	if end := b.pos + len(p); end > len(b.data) {
		b.data = append(b.data, make([]byte, end-len(b.data))...)
	}
	n := copy(b.data[b.pos:], p)
	b.pos += n
	return n, nil
}

func (b *seekBuffer) Len() int { return len(b.data) }

func (b *seekBuffer) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += int64(b.pos)
	case io.SeekEnd:
		offset += int64(len(b.data))
	default:
		return 0, errors.New("invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("negative position")
	}
	b.pos = int(offset)
	return offset, nil
}

func flacStream(t *testing.T) *profile.AudioProfile {
	t.Helper()
	p, err := profile.NewAudioProfile("flac")
	if err != nil {
		t.Skipf("flac encoder not available: %v", err)
	}
	for name, value := range map[string]any{
		profile.OptionSampleRate:    uint64(44100),
		profile.OptionSampleFormat:  "s16",
		profile.OptionChannelLayout: "stereo",
	} {
		if err := p.Set(name, value); err != nil {
			t.Fatalf("Set(%s): %v", name, err)
		}
	}
	return p
}

// encodeFLAC encodes a second of silence as FLAC to w, and returns how many
// samples it encoded
func encodeFLAC(t *testing.T, w io.Writer) int {
	t.Helper()
	output := profile.OutputWithName("flac")
	if output == nil {
		t.Skip("flac muxer not available")
	}
	enc, err := writer.NewWriter(w, output, writer.WithProfile(0, flacStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	const frameSize = 1024
	samples := 0
	for samples < 44100 {
		f := silentFrame(t, 0, frameSize)
		f.SetPts(int64(samples))
		if err := enc.Encode(f); err != nil {
			f.Close()
			t.Fatalf("Encode: %v", err)
		}
		f.Close()
		samples += frameSize
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return samples
}

// decodeFLAC decodes data, and returns how many samples it holds
func decodeFLAC(t *testing.T, data []byte) int {
	t.Helper()
	r, err := reader.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	defer r.Close()
	samples := 0
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		if f, ok := f.(*frame.AudioFrame); ok {
			samples += f.NumSamples()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := decoder.Add(0); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := r.Decode(context.Background(), nil, decoder); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return samples
}

func TestNewWriter_Seekable(t *testing.T) {
	// A file can seek, so the muxer rewrites the STREAMINFO header in place
	path := filepath.Join(t.TempDir(), "out.flac")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	samples := encodeFLAC(t, f)
	f.Close()
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if n := decodeFLAC(t, file); n != samples {
		t.Errorf("file: decoded %d samples, want %d", n, samples)
	}

	// A writer which seeks, but doesn't read, writes the same
	var buf seekBuffer
	encodeFLAC(t, &buf)
	if !bytes.Equal(buf.data, file) {
		t.Errorf("io.WriteSeeker: wrote %d bytes, which differ from the file's %d", len(buf.data), len(file))
	}
}

func TestNewWriter_NotSeekable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.flac")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	encodeFLAC(t, f)
	f.Close()
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	// A writer which can't seek, such as an HTTP response, gets the same
	// stream, with its header left as it was first written, rather than
	// the header's rewrite appended to the end
	var buf bytes.Buffer
	samples := encodeFLAC(t, struct{ io.Writer }{&buf})
	if buf.Len() != len(file) {
		t.Errorf("io.Writer: wrote %d bytes, want %d", buf.Len(), len(file))
	}
	if n := decodeFLAC(t, buf.Bytes()); n != samples {
		t.Errorf("io.Writer: decoded %d samples, want %d", n, samples)
	}

	// A pipe is a file, which is an io.Seeker, whose seeks fail
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	defer r.Close()
	done := make(chan []byte)
	go func() {
		data, _ := io.ReadAll(r)
		done <- data
	}()
	encodeFLAC(t, w)
	w.Close()
	if pipe := <-done; !bytes.Equal(pipe, buf.Bytes()) {
		t.Errorf("pipe: wrote %d bytes, which differ from the io.Writer's %d", len(pipe), buf.Len())
	}
}

func TestNewWriter_NotSeekable_MP4(t *testing.T) {
	// MP4 writes its index at the end, and seeks back to the start for it,
	// so it can't be written to a writer which can't seek
	var buf bytes.Buffer
	if _, err := writer.NewWriter(struct{ io.Writer }{&buf}, profile.OutputWithName("mp4"), writer.WithProfile(0, audioStream(t))); err == nil {
		t.Fatal("NewWriter: expected an error for MP4 to a writer which can't seek")
	}

	// Fragmented MP4 can, as its index comes first and each fragment has
	// its own
	output := profile.OutputWithName("mp4")
	output.Opts = json.RawMessage(`{"movflags":"frag_keyframe+empty_moov"}`)
	w, err := writer.NewWriter(struct{ io.Writer }{&buf}, output, writer.WithProfile(0, audioStream(t)))
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	for i := range 10 {
		f := silentFrame(t, 0, 1024)
		f.SetPts(int64(i * 1024))
		if err := w.Encode(f); err != nil {
			f.Close()
			t.Fatalf("Encode: %v", err)
		}
		f.Close()
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	r, err := reader.NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	defer r.Close()
	packets := 0
	if err := r.Decode(context.Background(), func(*ff.AVPacket) error {
		packets++
		return nil
	}, nil); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if packets == 0 {
		t.Fatal("expected packets in fragmented MP4")
	}
}
