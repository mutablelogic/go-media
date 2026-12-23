package reader_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	reader "github.com/mutablelogic/go-media/reader"
)

// wav returns a WAV file's bytes
func wav(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "etc", "test", "jfk.wav"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return data
}

// decodeSamples decodes the first stream of r, and returns how many samples
// it decoded, and Decode's error
func decodeSamples(t *testing.T, r io.Reader) (int, error) {
	t.Helper()
	rd, err := reader.NewReader(r)
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	defer rd.Close()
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
	return samples, rd.Decode(context.Background(), nil, decoder)
}

// emptyReader returns nothing, and no error, before each read of r
type emptyReader struct {
	r     io.Reader
	empty bool
}

func (e *emptyReader) Read(p []byte) (int, error) {
	if e.empty = !e.empty; e.empty {
		return 0, nil
	}
	return e.r.Read(p)
}

func TestNewReader_ReadError(t *testing.T) {
	// A read which fails part way through is the reader's error, not the
	// end of the stream
	broken := errors.New("broken")
	samples, err := decodeSamples(t, io.MultiReader(io.LimitReader(bytes.NewReader(wav(t)), 64<<10), iotest.ErrReader(broken)))
	if !errors.Is(err, broken) {
		t.Fatalf("Decode: got %v, want %v", err, broken)
	}
	if samples == 0 {
		t.Error("expected the samples before the error")
	}
}

func TestNewReader_Truncated(t *testing.T) {
	// A truncated upload is reported as one
	_, err := decodeSamples(t, io.MultiReader(io.LimitReader(bytes.NewReader(wav(t)), 64<<10), iotest.ErrReader(io.ErrUnexpectedEOF)))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Decode: got %v, want %v", err, io.ErrUnexpectedEOF)
	}
}

func TestNewReader_ProbeError(t *testing.T) {
	// A read error while the input is probed is returned as itself
	broken := errors.New("broken")
	_, err := reader.NewReader(io.MultiReader(io.LimitReader(bytes.NewReader(wav(t)), 16), iotest.ErrReader(broken)))
	if !errors.Is(err, broken) {
		t.Fatalf("NewReader: got %v, want %v", err, broken)
	}
}

func TestNewReader_EmptyReads(t *testing.T) {
	// A read which returns nothing, and no error, isn't the end
	want, err := decodeSamples(t, bytes.NewReader(wav(t)))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	got, err := decodeSamples(t, &emptyReader{r: bytes.NewReader(wav(t))})
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got != want {
		t.Errorf("decoded %d samples, want %d", got, want)
	}

	// But a reader which only returns nothing is stuck
	if _, err := reader.NewReader(iotest.OneByteReader(eternalEmpty{})); !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("NewReader: got %v, want %v", err, io.ErrNoProgress)
	}
}

// eternalEmpty always returns nothing, and no error
type eternalEmpty struct{}

func (eternalEmpty) Read([]byte) (int, error) { return 0, nil }
