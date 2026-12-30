package reader_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// silent returns the address of a server which accepts connections, and sends
// nothing
func silent(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()
	return listener.Addr().String()
}

func count(t *testing.T, r *reader.Reader, ctx context.Context) (int, error) {
	t.Helper()
	n := 0
	err := r.Decode(ctx, func(*reader.Packet) error { n++; return nil }, nil)
	return n, err
}

func Test_OpenContext(t *testing.T) {
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	assert.NoError(t, r.Close())

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = reader.Open(ctx, filepath.Join("..", "etc", "test", "sample.mp4"))
	assert.Equal(t, context.Canceled, err)
}

func Test_OpenContext_silent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := reader.Open(ctx, "http://"+silent(t)+"/a.wav")
	assert.Equal(t, context.DeadlineExceeded, err)
	assert.Less(t, time.Since(start), 5*time.Second)
}

// convert copies a file to another format, and returns its data
func convert(t *testing.T, from, format string) []byte {
	t.Helper()
	r, err := reader.Open(t.Context(), from)
	require.NoError(t, err)
	defer r.Close()
	path := filepath.Join(t.TempDir(), "out."+format)
	output := profile.OutputWithName(format)
	var opts []writer.Opt
	for index, stream := range r.Streams() {
		if output.Supports(stream) {
			opts = append(opts, writer.WithProfile(index, stream))
		}
	}
	w, err := writer.Create(t.Context(), path, output, opts...)
	require.NoError(t, err)
	require.NoError(t, r.Decode(t.Context(), w.WritePacket, nil))
	require.NoError(t, w.Close())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

// A read which is waiting is stopped, without the part of a packet which it has.
// It then needs a seek, after which every packet is read.
func Test_Decode_stalled(t *testing.T) {
	type packet struct {
		stream int
		pts    int64
		data   string
	}
	read := func(ctx context.Context, r *reader.Reader) (result []packet, err error) {
		err = r.Decode(ctx, func(p *reader.Packet) error {
			result = append(result, packet{p.StreamIndex(), p.Pts(), string(p.Bytes())})
			return nil
		}, nil)
		return result, err
	}
	sample := filepath.Join("..", "etc", "test", "sample.mp4")
	for format, from := range map[string]string{
		"mp4": sample, "matroska": sample, "mpegts": sample, "flv": sample,
		"wav": filepath.Join("..", "etc", "test", "jfk.wav"),
	} {
		t.Run(format, func(t *testing.T) {
			data := convert(t, from, format)
			stalled := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "", time.Time{}, &stall{Reader: bytes.NewReader(data), at: int64(len(data)*6/10 + 7), resume: stalled, done: r.Context().Done()})
			}))
			defer server.Close()

			whole, err := reader.NewReader(bytes.NewReader(data))
			require.NoError(t, err)
			defer whole.Close()
			want, err := read(t.Context(), whole)
			require.NoError(t, err)

			// So that it doesn't stall while it's opening, a short seek is a new
			// request, rather than reading up to there
			r, err := reader.Open(t.Context(), server.URL, reader.WithInput("", "probesize=100000", "short_seek_size=1000"))
			require.NoError(t, err)
			defer r.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			start := time.Now()
			got, err := read(ctx, r)
			assert.Equal(t, context.DeadlineExceeded, err)
			assert.Less(t, time.Since(start), 5*time.Second)
			require.NotEmpty(t, got)
			require.Less(t, len(got), len(want))
			for i := range got {
				require.True(t, want[i] == got[i], "packet %d", i)
			}

			close(stalled)
			_, err = read(t.Context(), r)
			assert.ErrorIs(t, err, gomedia.ErrBadParameter)
			require.NoError(t, r.Seek(0, r.StartTime(0)))
			got, err = read(t.Context(), r)
			assert.NoError(t, err)
			assert.Len(t, got, len(want))
		})
	}
}

// stall is a file which stops at a position, until it's resumed, when it's read from
// its start. Opening some formats also reads their end.
type stall struct {
	*bytes.Reader
	start        bool
	at           int64
	resume, done <-chan struct{}
}

func (s *stall) Read(p []byte) (int, error) {
	pos, _ := s.Seek(0, io.SeekCurrent)
	if pos < s.at/10 {
		s.start = true
	}
	if s.start && pos == s.at {
		select {
		case <-s.resume:
		case <-s.done:
			return 0, io.ErrClosedPipe
		}
	} else if limit := s.at - pos; s.start && limit > 0 && int64(len(p)) > limit {
		p = p[:limit]
	}
	return s.Reader.Read(p)
}

// A file has every packet, though cancelled between them
func Test_Decode_resume(t *testing.T) {
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	all, err := count(t, r, t.Context())
	require.NoError(t, err)
	require.NoError(t, r.Seek(0, 0))

	first := 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	assert.Equal(t, context.Canceled, r.Decode(ctx, func(*reader.Packet) error {
		if first++; first == all/2 {
			cancel()
		}
		return nil
	}, nil))
	rest, err := count(t, r, t.Context())
	assert.NoError(t, err)
	assert.Equal(t, all, first+rest)
}

// A seek which waits is stopped, and there's then another before it's read
func Test_Seek_stalled(t *testing.T) {
	data := convert(t, filepath.Join("..", "etc", "test", "sample.mp4"), "mpegts")
	var stalled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stalled.Load() {
			<-r.Context().Done()
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	r, err := reader.Open(t.Context(), server.URL, reader.WithInput("", "probesize=100000", "short_seek_size=1000"))
	require.NoError(t, err)
	defer r.Close()

	none := func(*reader.Packet) error { return nil }
	for name, fn := range map[string]func(context.Context) error{
		"KeyframeBefore": func(ctx context.Context) error {
			_, err := r.KeyframeBefore(ctx, 3*time.Second)
			return err
		},
		"Decode": func(ctx context.Context) error {
			return r.Decode(ctx, none, nil, reader.WithRange(3*time.Second, 0))
		},
	} {
		stalled.Store(true)
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		assert.Equal(t, context.DeadlineExceeded, fn(ctx), name)
		cancel()
		assert.ErrorIs(t, r.Decode(t.Context(), none, nil), gomedia.ErrBadParameter, name)
		stalled.Store(false)
		require.NoError(t, r.Seek(0, r.StartTime(0)))
		n, err := count(t, r, t.Context())
		assert.NoError(t, err, name)
		assert.Greater(t, n, 300, name)
	}
}
