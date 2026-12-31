package reader_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	phototest "github.com/mutablelogic/go-media/internal/phototest"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func openFile(t *testing.T, path string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

// packets returns every packet which is read
func packets(t *testing.T, r *reader.Reader) (result []string) {
	t.Helper()
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		result = append(result, string(p.Bytes()))
		return nil
	}, nil))
	return result
}

// A photo's orientation is known before it's decoded, and it's still read from its start
func Test_Rotation_photo(t *testing.T) {
	for i, want := range phototest.Orientations {
		data := phototest.JPEG(t, i+1)
		path := filepath.Join(t.TempDir(), "photo.jpg")
		require.NoError(t, os.WriteFile(path, data, 0o600))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "photo.jpg", time.Time{}, bytes.NewReader(data))
		}))
		defer server.Close()
		memory, err := reader.NewReader(bytes.NewReader(data))
		require.NoError(t, err)
		defer memory.Close()

		for name, r := range map[string]*reader.Reader{"file": openFile(t, path), "http": openFile(t, server.URL), "memory": memory} {
			assert.Equal(t, want.Rotation, r.Rotation(0), "%s %d", name, i+1)
			assert.Equal(t, want.Mirrored, r.Mirrored(0), "%s %d", name, i+1)
			assert.Len(t, packets(t, r), 1, name)
			assert.Equal(t, want.Rotation, r.Rotation(0), "%s %d", name, i+1)
		}
	}

	// It isn't looked for when it can't go back
	r, err := reader.NewReader(io.MultiReader(bytes.NewReader(phototest.JPEG(t, 6))))
	require.NoError(t, err)
	defer r.Close()
	assert.Zero(t, r.Rotation(0))
	assert.Len(t, packets(t, r), 1)
}

// Looking for it doesn't change what's read, wherever the reader is, and it doesn't
// wait for Decode
func Test_Rotation_ahead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.mkv")
	require.NoError(t, os.WriteFile(path, convert(t, filepath.Join("..", "etc", "test", "sample.mp4"), "matroska"), 0o600))
	want := packets(t, openFile(t, path))
	r := openFile(t, path)
	assert.Zero(t, r.Rotation(0))
	assert.Zero(t, r.Rotation(1))
	assert.Equal(t, want, packets(t, r))

	// At the end, and after a seek
	assert.Zero(t, r.Rotation(0))
	require.NoError(t, r.Seek(t.Context(), 0, 0))
	other := openFile(t, path)
	require.NoError(t, other.Seek(t.Context(), 0, 0))
	assert.Equal(t, packets(t, other), packets(t, r))

	// In the middle, where it's also stopped before what was read ahead is
	r = openFile(t, path)
	var got []string
	next := func(n int) {
		t.Helper()
		require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
			got = append(got, string(p.Bytes()))
			assert.Zero(t, r.Rotation(0))
			if n--; n == 0 {
				return io.EOF
			}
			return nil
		}, nil))
	}
	next(5)
	assert.Zero(t, r.Rotation(0))
	next(2)
	next(-1)
	assert.Equal(t, want, got)

	require.NoError(t, r.Close())
	assert.Zero(t, r.Rotation(0))
}

// H.264 may only have it in its frames, as a display orientation SEI message
func Test_Rotation_h264(t *testing.T) {
	p, err := profile.NewVideoProfile("libx264")
	if err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "plain.h264")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("h264"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=128x64:rate=25:duration=1,format=yuv420p[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	// Payload 47: not cancelled, not flipped, and 0x4000 of 0x10000 counterclockwise
	sei := []byte{0, 0, 0, 1, 6, 47, 3, 0x08, 0x00, 0x20, 0x80}
	at := bytes.Index(data, []byte{0, 0, 1, 0x65})
	require.Positive(t, at)
	data = bytes.Join([][]byte{data[:at], sei, data[at:]}, nil)
	path = filepath.Join(t.TempDir(), "turned.h264")
	require.NoError(t, os.WriteFile(path, data, 0o600))

	r := openFile(t, path)
	assert.Equal(t, 270, r.Rotation(0))
	assert.False(t, r.Mirrored(0))
	n := 0
	decoder, err := reader.NewDecoder(func(frame.Frame) error { n++; return nil })
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	require.NoError(t, r.Decode(t.Context(), nil, decoder))
	assert.Equal(t, 25, n)
}
