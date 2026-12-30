package writer_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// silent returns the address of a server which accepts connections, and doesn't
// answer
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

func Test_CreateContext_silent(t *testing.T) {
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	url := "rtmp://" + silent(t) + "/live/key"

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = writer.Create(ctx, url, profile.OutputWithName("flv"), writer.WithProfile(0, audio))
	assert.Equal(t, context.DeadlineExceeded, err)
	assert.Less(t, time.Since(start), 5*time.Second)

	// Also when it's opened later
	w, err := writer.Create(t.Context(), url, profile.OutputWithName("flv"))
	require.NoError(t, err)
	ctx, cancel = context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start = time.Now()
	assert.Equal(t, context.DeadlineExceeded, w.Open(ctx, map[int]profile.Profile{0: audio}))
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.True(t, w.Closed())
	assert.NoError(t, w.Close())
}

// A file which exists isn't changed when it's cancelled already
func Test_OpenContext_cancelled(t *testing.T) {
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "out.mp4")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("mp4"))
	require.NoError(t, err)
	assert.ErrorIs(t, w.Open(ctx, map[int]profile.Profile{0: audio}), context.Canceled)
	assert.True(t, w.Closed())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "before", string(data))
}
