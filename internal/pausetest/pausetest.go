// Package pausetest serves a file over HTTP, from a server which can stop part of the
// way through a response
package pausetest

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	// Packages
	require "github.com/stretchr/testify/require"
)

// Server serves a file
type Server struct {
	URL     string
	paused  atomic.Bool
	waiting chan struct{}
}

// New returns a server for the file with a path, until the test ends
func New(t *testing.T, path string) *Server {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	s := &Server{waiting: make(chan struct{}, 10)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.paused.CompareAndSwap(true, false) {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
			return
		}
		var from int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(data)-1, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(len(data)-from))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(data[from:min(from+100, len(data))])
		w.(http.Flusher).Flush()
		s.waiting <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

// Pause makes the next response, and only that one, stop after its start, until whoever
// asked for it hangs up
func (s *Server) Pause() {
	s.paused.Store(true)
}

// Waiting receives when a response has stopped
func (s *Server) Waiting() <-chan struct{} {
	return s.waiting
}
