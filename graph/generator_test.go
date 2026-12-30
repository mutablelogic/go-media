package graph_test

import (
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// pictures appends the timestamp and pixels of each RGBA frame
func pictures(to *[]string) func(frame.Frame) error {
	return func(f frame.Frame) error {
		v, sum := f.(*frame.VideoFrame), crc32.NewIEEE()
		for y := range v.Height() {
			from := y * v.AVFrame.Linesize(0)
			sum.Write(v.AVFrame.Bytes(0)[from : from+v.Width()*4])
		}
		*to = append(*to, fmt.Sprintf("%.3f %dx%d %08x", float64(v.AVFrame.Pts())*ff.AVUtil_rational_q2d(v.AVFrame.TimeBase()), v.Width(), v.Height(), sum.Sum32()))
		return nil
	}
}

// quote returns a path or URL as the value of a filter's option
func quote(path string) string {
	return "'" + strings.ReplaceAll(filepath.ToSlash(path), ":", `\:`) + "'"
}

// Frames are the same as when FFmpeg runs the graph
func Test_Run_generators(t *testing.T) {
	movie, err := filepath.Abs(samplePath("sample.mp4"))
	require.NoError(t, err)
	for name, text := range map[string]string{
		"pattern": "testsrc2=size=64x48:rate=10:duration=1,format=rgba",
		"ends":    "color=red:size=64x48:rate=10[a];testsrc2=size=32x24:rate=25:duration=1[b];[a][b]overlay=shortest=1,format=rgba",
		"joined":  "color=red:size=64x48:rate=10:duration=1[a];color=blue:size=64x48:rate=25:duration=1[b];[a][b]concat,format=rgba",
		// Only transparent when it's in a format which has it
		"transparent": "testsrc2=size=64x48:rate=10:duration=1[a];color=red@0.5:size=32x24:rate=10:duration=1,format=rgba[b];[a][b]overlay,format=rgba",
		"movie":       "movie=" + quote(movie) + ",scale=64:48,format=rgba",
	} {
		t.Run(name, func(t *testing.T) {
			r, err := reader.Open(t.Context(), text, reader.WithInput("lavfi"))
			if err != nil {
				t.Skip("lavfi: ", err)
			}
			defer r.Close()
			var want, got []string
			dec, err := reader.NewDecoder(pictures(&want))
			require.NoError(t, err)
			require.NoError(t, dec.Add(0))
			require.NoError(t, r.Decode(t.Context(), nil, dec))
			require.NotEmpty(t, want)

			g := graph.New()
			defer g.Close()
			_, err = g.AddFrameTarget("out", pictures(&got))
			require.NoError(t, err)
			require.NoError(t, g.Parse(text+"[out:0]"))
			require.NoError(t, g.Run(t.Context()))
			assert.Equal(t, want, got)

			// It starts again
			got = nil
			require.NoError(t, g.Run(t.Context()))
			assert.Equal(t, want, got)
		})
	}
}

// A filter with more than one output, one of which may end first
func Test_Run_generator_outputs(t *testing.T) {
	movie, err := filepath.Abs(samplePath("sample.mp4"))
	require.NoError(t, err)
	want := decode(t, movie)
	g := graph.New()
	defer g.Close()
	got := collect(t, g)
	require.NoError(t, g.Parse("movie="+quote(movie)+":streams=dv+da[out:0][out:1]"))
	require.NoError(t, g.Run(t.Context()))
	require.Len(t, got, 2)
	for i := range got {
		assert.Len(t, got[i].at, len(want[i].at))
		assert.InDelta(t, want[i].last(), got[i].last(), 0.05)
	}
}

// Another filter's commands change it
func Test_Run_generator_commands(t *testing.T) {
	g := graph.New()
	defer g.Close()
	var got []string
	_, err := g.AddFrameTarget("out", pictures(&got))
	require.NoError(t, err)
	require.NoError(t, g.Parse("color@bg=red:size=64x48:rate=2:duration=3[a];[a]sendcmd=c='1 bg color blue',format=rgba[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	require.Len(t, got, 6)
	pixels := func(i int) string { return strings.Fields(got[i])[2] }
	assert.Equal(t, pixels(0), pixels(1))
	assert.NotEqual(t, pixels(0), pixels(5))
}

// A file isn't read to its end for an output which has ended
func Test_Run_generator_short(t *testing.T) {
	path := makeFile(t, "testsrc2=size=64x48:rate=25:duration=20[file:0];sine=sample_rate=48000:duration=1[file:1]")
	g := graph.New()
	defer g.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	video := new(track)
	_, err := g.AddFrameTarget("out", func(f frame.Frame) error {
		if f.Stream() == 0 {
			if video.add(f); video.last() >= 2 {
				cancel()
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("movie="+quote(path)+":streams=dv+da[out:0][a];[a]atrim=end=0.5[out:1]"))
	require.ErrorIs(t, g.Run(ctx), context.Canceled)
	assert.Less(t, len(video.at), 100)
}

// A filter's input is only opened once at a time, as a device's has to be
func Test_Run_generator_input(t *testing.T) {
	data, err := os.ReadFile(samplePath("jfk.wav"))
	require.NoError(t, err)
	one, overlaps := make(chan struct{}, 1), atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case one <- struct{}{}:
			defer func() { <-one }()
		case <-time.After(2 * time.Second):
			overlaps.Add(1)
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		w.Write(data)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	g := graph.New()
	defer g.Close()
	n := 0
	_, err = g.AddFrameTarget("out", func(frame.Frame) error {
		n++
		return io.EOF
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("amovie="+quote(server.URL+"/jfk.wav")+":format_name=wav[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.Equal(t, 1, n)
	assert.Zero(t, overlaps.Load())
}

// It's cancelled though a target never has a frame
func Test_Run_generator_cancel(t *testing.T) {
	for _, text := range []string{
		"testsrc2=size=64x48,select=0[out:0]",
		"sine,atrim=start=1000000[out:0]",
		"testsrc2=size=64x48,select=0[a];color=size=64x48[b];[a][b]overlay[out:0]",
	} {
		g := graph.New()
		defer g.Close()
		got := collect(t, g)
		require.NoError(t, g.Parse(text))
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		start := time.Now()
		assert.ErrorIs(t, g.Run(ctx), context.DeadlineExceeded, text)
		assert.Less(t, time.Since(start), 5*time.Second, text)
		assert.Empty(t, got, text)
	}
}

// The frames which are in the graph are passed on when it's cancelled
func Test_Run_generator_flush(t *testing.T) {
	g := graph.New()
	defer g.Close()
	path := addPath(t, g, "mp4")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	_, err := g.AddFrameTarget("count", func(frame.Frame) error {
		if n++; n == 10 {
			cancel()
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=64x48:rate=25,split[a][count:0];[a]reverse[file:0]"))
	require.ErrorIs(t, g.Run(ctx), context.Canceled)
	got := decode(t, path)
	require.NotEmpty(t, got)
	assert.GreaterOrEqual(t, len(got[0].at), 10)
}

// An error has the name of its node, once
func Test_Run_generator_error(t *testing.T) {
	g := graph.New()
	defer g.Close()
	collect(t, g)
	data, err := os.ReadFile(samplePath("sample.mp4"))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "film.mp4")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	require.NoError(t, g.Parse("movie@film="+quote(path)+"[out:0]"))
	require.NoError(t, os.Remove(path))
	err = g.Run(t.Context())
	require.ErrorContains(t, err, "film: ")
	assert.Equal(t, 1, strings.Count(err.Error(), "film: "), err.Error())
}
