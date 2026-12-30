package graph_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

////////////////////////////////////////////////////////////////////////////////
// HELPERS

// track is the frames of a stream
type track struct {
	at      []float64 // When each frame starts, in seconds
	samples int
	width   int
}

func (tr *track) add(f frame.Frame) {
	var raw *ff.AVFrame
	switch f := f.(type) {
	case *frame.VideoFrame:
		raw, tr.width = f.AVFrame, f.Width()
	case *frame.AudioFrame:
		raw = f.AVFrame
		tr.samples += f.NumSamples()
	}
	tr.at = append(tr.at, float64(raw.Pts())*ff.AVUtil_rational_q2d(raw.TimeBase()))
}

func (tr *track) last() float64 {
	return tr.at[len(tr.at)-1]
}

// tracks collects the frames of each of a target's pads
type tracks map[int]*track

func (t tracks) add(f frame.Frame) error {
	if t[f.Stream()] == nil {
		t[f.Stream()] = new(track)
	}
	t[f.Stream()].add(f)
	return nil
}

// decode returns the frames in a file
func decode(t *testing.T, path string) tracks {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	result := make(tracks)
	dec, err := reader.NewDecoder(result.add)
	require.NoError(t, err)
	for index := range r.Streams() {
		require.NoError(t, dec.Add(index))
	}
	require.NoError(t, r.Decode(context.Background(), nil, dec))
	return result
}

// collect adds a frame target, "out", and returns its frames
func collect(t *testing.T, g *graph.Graph) tracks {
	t.Helper()
	result := make(tracks)
	if g.Node("out") != nil {
		require.NoError(t, g.Remove("out"))
	}
	_, err := g.AddFrameTarget("out", result.add)
	require.NoError(t, err)
	return result
}

// addPath adds a target, "file", in place of "out", which writes a file, with
// MPEG-4 and AAC, and returns its path
func addPath(t *testing.T, g *graph.Graph, format string) string {
	t.Helper()
	for _, name := range []string{"out", "file"} {
		if g.Node(name) != nil {
			require.NoError(t, g.Remove(name))
		}
	}
	path := filepath.Join(t.TempDir(), "out."+format)
	w, err := writer.Create(t.Context(), path, profile.OutputWithName(format))
	require.NoError(t, err)
	_, err = g.AddTarget("file", w, graph.WithProfile(videoProfile(t, "mpeg4", nil)), graph.WithProfile(audioProfile(t, "aac", nil)))
	require.NoError(t, err)
	return path
}

func samplePath(name string) string {
	return filepath.Join("..", "etc", "test", name)
}

////////////////////////////////////////////////////////////////////////////////
// RUN

func Test_Run(t *testing.T) {
	want := decode(t, samplePath("sample.mp4"))
	for _, format := range []string{"mp4", "matroska"} {
		g := newGraph(t)
		path := addPath(t, g, format)
		require.NoError(t, g.Parse("[cam:v]scale=64:48[file:0];[cam:a]volume=0.5[file:1]"))
		require.NoError(t, g.Run(t.Context()))
		got := decode(t, path)
		require.Len(t, got, 2)

		video, audio := got[0], got[1]
		assert.Equal(t, 64, video.width)
		assert.Len(t, video.at, len(want[0].at), format)
		assert.InDelta(t, want[0].last(), video.last(), 0.05)
		assert.InDelta(t, want[1].samples, audio.samples, 2048, format)
		assert.InDelta(t, want[1].last(), audio.last(), 0.1)
	}
}

// Frames which filters add, leave out or move are at the times they give them
func Test_Run_timing(t *testing.T) {
	source := decode(t, samplePath("sample.mp4"))[0]
	n := len(source.at)
	for text, want := range map[string]struct {
		frames int
		last   float64
	}{
		"setpts=2*PTS":             {n, 2 * source.last()},
		"setpts=0.5*PTS":           {n/2 + 1, source.last() / 2},
		"select='not(mod(n\\,4))'": {(n + 3) / 4, source.last()},
		"trim=duration=1":          {25, 1},
		"fps=5":                    {n / 5, source.last()},
	} {
		g := newGraph(t)
		path := addPath(t, g, "mp4")
		require.NoError(t, g.Parse("[cam:v]scale=64:48,"+text+"[file:0]"), text)
		require.NoError(t, g.Run(t.Context()), text)
		got := decode(t, path)[0]
		assert.InDelta(t, want.frames, len(got.at), 2, text)
		assert.InDelta(t, want.last, got.last(), 0.25, text)
		for i := 1; i < len(got.at); i++ {
			assert.Greater(t, got.at[i], got.at[i-1], text)
		}
	}
}

// A writer which was made with its streams, one of which has an id which isn't
// its index
func Test_Run_profiles(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	path := filepath.Join(t.TempDir(), "out.mka")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithProfile(3, audioProfile(t, "aac", map[string]any{
		profile.OptionSampleRate: uint64(16000), profile.OptionSampleFormat: "fltp", profile.OptionChannelLayout: "mono",
	})))
	require.NoError(t, err)
	_, err = g.AddTarget("file", w)
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:a]aresample=16000,aformat=channel_layouts=mono[file:3]"))
	require.NoError(t, g.Run(t.Context()))
	want := decode(t, samplePath("sample.mp4"))[1]
	assert.InDelta(t, want.last(), decode(t, path)[0].last(), 0.2)
}

// Matroska's timestamps are milliseconds, which aren't exact for audio
func Test_Run_audio_timestamps(t *testing.T) {
	g := graph.New()
	defer g.Close()
	_, err := g.AddSource("many", many(t))
	require.NoError(t, err)
	got := collect(t, g)
	require.NoError(t, g.Parse("[many:0][out:0]"))
	require.NoError(t, g.Run(t.Context()))
	require.NotEmpty(t, got[0].at)
	for i, at := range got[0].at[1:] {
		assert.InDelta(t, 1024.0/44100, at-got[0].at[i], 1e-9)
	}
}

// A source's timestamps may not start at zero, and the graph's do
func Test_Run_start(t *testing.T) {
	g := newGraph(t)
	path := addPath(t, g, "matroska")
	require.NoError(t, g.Parse("[cam:v]scale=64:48,trim=duration=1,setpts=PTS+10/TB[file:0];[cam:a]atrim=duration=1,asetpts=PTS+10.5/TB[file:1]"))
	require.NoError(t, g.Run(t.Context()))
	want := decode(t, path)
	require.InDelta(t, 10, want[0].at[0], 0.05)
	require.InDelta(t, 10.5, want[1].at[0], 0.05)

	g = graph.New()
	defer g.Close()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	_, err = g.AddSource("late", r)
	require.NoError(t, err)
	got := collect(t, g)
	require.NoError(t, g.Parse("[late:v][out:0];[late:a][out:1]"))
	require.NoError(t, g.Run(t.Context()))
	assert.InDelta(t, 0, min(got[0].at[0], got[1].at[0]), 0.03)

	// The streams are as far apart as they were
	assert.InDelta(t, want[0].at[0]-want[1].at[0], got[0].at[0]-got[1].at[0], 0.001)
}

func Test_Run_threads(t *testing.T) {
	g := graph.New(graph.WithThreads(2))
	defer g.Close()
	got := collect(t, g)
	require.NoError(t, g.Parse("testsrc2=size=64x48:rate=10:duration=2,hflip[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.Len(t, got[0].at, 20)
}

////////////////////////////////////////////////////////////////////////////////
// SEVERAL SOURCES

func Test_Run_sources(t *testing.T) {
	g := newGraph(t)
	_, err := g.AddSource("other", open(t, "sample.mp4"))
	require.NoError(t, err)
	_, err = g.AddSource("speech", open(t, "jfk.wav"))
	require.NoError(t, err)
	got := collect(t, g)
	require.NoError(t, g.Parse("[cam:v]scale=64:48[big];[other:v]scale=32:24,trim=duration=1[small];[big][small]overlay[out:0];[cam:a][speech:a]amix[out:1]"))
	require.NoError(t, g.Run(t.Context()))
	want := decode(t, samplePath("sample.mp4"))
	assert.Len(t, got[0].at, len(want[0].at))
	speech := decode(t, samplePath("jfk.wav"))[0]
	assert.InDelta(t, max(want[1].last(), speech.last()), got[1].last(), 0.2)
	assert.Zero(t, got[0].at[0])
}

// One after the other, from a source each
func Test_Run_concat(t *testing.T) {
	g := newGraph(t)
	_, err := g.AddSource("next", open(t, "sample.mp4"))
	require.NoError(t, err)
	got := collect(t, g)
	require.NoError(t, g.Parse("[cam:v]scale=64:48[a];[next:v]scale=64:48[b];[a][b]concat[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	want := decode(t, samplePath("sample.mp4"))[0]
	assert.Len(t, got[0].at, 2*len(want.at))
}

// makeFile writes a file with a graph which has no source. It's MP4, as FFmpeg
// 8.0 doesn't remove the encoder's padding from the audio of a Matroska file.
func makeFile(t *testing.T, text string) string {
	t.Helper()
	g := graph.New()
	defer g.Close()
	path := addPath(t, g, "mp4")
	require.NoError(t, g.Parse(text))
	require.NoError(t, g.Run(t.Context()))
	return path
}

func addSource(t *testing.T, g *graph.Graph, name, path string, opts ...graph.SourceOpt) {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	_, err = g.AddSource(name, r, opts...)
	require.NoError(t, err)
}

// Sources of different frame rates and lengths
func Test_Run_rates(t *testing.T) {
	slow := makeFile(t, "testsrc2=size=64x48:rate=10:duration=3[file:0];sine=sample_rate=8000:duration=3[file:1]")
	fast := makeFile(t, "testsrc2=size=64x48:rate=30:duration=1[file:0];sine=sample_rate=48000:duration=1[file:1]")
	for text, want := range map[string]struct {
		frames int
		last   float64
	}{
		"[slow:v][fast:v]overlay[file:0];[slow:a][fast:a]amix[file:1]":                    {30, 2.9},
		"[fast:v][slow:v]overlay[file:0];[slow:a][fast:a]amix[file:1]":                    {50, 2.9}, // The last of the first is kept, at the times of the second
		"[slow:v][slow:a][fast:v][fast:a]concat=n=2:v=1:a=1[v][file:1];[v]fps=30[file:0]": {120, 4},
		"[fast:v][fast:a][slow:v][slow:a]concat=n=2:v=1:a=1[v][file:1];[v]fps=10[file:0]": {40, 4},
	} {
		g := graph.New()
		addSource(t, g, "slow", slow)
		addSource(t, g, "fast", fast)
		path := addPath(t, g, "mp4")
		require.NoError(t, g.Parse(text), text)
		require.NoError(t, g.Run(t.Context()), text)
		require.NoError(t, g.Close())
		got := decode(t, path)
		assert.InDelta(t, want.frames, len(got[0].at), 3, text)
		assert.InDelta(t, want.last, got[0].last(), 0.15, text)
		assert.InDelta(t, want.last, got[1].last(), 0.15, text)
	}
}

// counter counts what's read
type counter struct {
	*bytes.Reader
	n atomic.Int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// A source which isn't needed yet waits
func Test_Run_waits(t *testing.T) {
	data, err := os.ReadFile(samplePath("jfk.wav"))
	require.NoError(t, err)
	later := &counter{Reader: bytes.NewReader(data)}
	r, err := reader.NewReader(later)
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	addSource(t, g, "now", samplePath("jfk.wav"))
	_, err = g.AddSource("later", r)
	require.NoError(t, err)
	samples, most := 0, int64(0)
	_, err = g.AddFrameTarget("out", func(f frame.Frame) error {
		if samples += f.(*frame.AudioFrame).NumSamples(); samples < 16000*10 {
			most = later.n.Load()
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[now:a][later:a]concat=v=0:a=1[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.Equal(t, 2*176000, samples)
	assert.Less(t, most, int64(len(data)/2))
}

func Test_Run_shared_clock(t *testing.T) {
	first := makeFile(t, "testsrc2=size=64x48:rate=10:duration=1,setpts=PTS+10/TB[file:0]")
	second := makeFile(t, "testsrc2=size=64x48:rate=10:duration=1,setpts=PTS+10.5/TB[file:0]")
	for _, test := range []struct {
		opts []graph.SourceOpt
		want float64
	}{
		{nil, 0},
		{[]graph.SourceOpt{graph.WithSharedClock()}, 0.5},
		{[]graph.SourceOpt{graph.WithSharedClock(), graph.WithLive()}, 0.5},
	} {
		g := graph.New()
		addSource(t, g, "second", second, test.opts...)
		addSource(t, g, "first", first, test.opts...)
		got := collect(t, g)
		require.NoError(t, g.Parse("[first:v][out:0];[second:v][out:1]"))
		require.NoError(t, g.Run(t.Context()))
		require.NoError(t, g.Close())
		assert.InDelta(t, 0, got[0].at[0], 0.001)
		assert.InDelta(t, test.want, got[1].at[0], 0.001)
	}
}

// A live source doesn't wait for a target which is slow, whose frames have a
// gap, and one which isn't live does
func Test_Run_live(t *testing.T) {
	for _, test := range []struct {
		name string
		opts []graph.SourceOpt
		gap  bool
	}{{"live", []graph.SourceOpt{graph.WithLive()}, true}, {"waits", nil, false}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r, err := reader.Open(t.Context(), "testsrc2=size=64x48:rate=50,realtime", reader.WithInput("lavfi"))
			if err != nil {
				t.Skip("lavfi isn't built in: ", err)
			}
			assert.False(t, r.IsDevice())
			g := graph.New()
			defer g.Close()
			_, err = g.AddSource("cam", r, test.opts...)
			require.NoError(t, err)

			// It started before the graph runs
			time.Sleep(100 * time.Millisecond)
			var got track
			_, err = g.AddFrameTarget("out", func(f frame.Frame) error {
				if got.add(f); len(got.at) == 5 {
					time.Sleep(2 * time.Second)
				} else if len(got.at) == 60 {
					return io.EOF
				}
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, g.Parse("[cam:v][out:0]"))
			require.NoError(t, g.Run(t.Context()))
			assert.Zero(t, got.at[0])
			gap := 0.0
			for i := 1; i < len(got.at); i++ {
				gap = max(gap, got.at[i]-got.at[i-1])
			}
			if test.gap {
				assert.Greater(t, gap, 0.3)

				// The next frame isn't one from before it waited
				assert.Greater(t, got.at[5]-got.at[4], 0.3)
			} else {
				assert.InDelta(t, 0.02, gap, 0.001)
			}
		})
	}
}

////////////////////////////////////////////////////////////////////////////////
// STOPPING

// The output is complete when it's cancelled
func Test_Run_cancel(t *testing.T) {
	for name, text := range map[string]string{
		"source":  "[cam:v]scale=64:48[file:0];[cam:a][file:1];[cam:v]scale=16:16[count:0]",
		"endless": "testsrc2=size=64x48:rate=25[file:0];testsrc2=size=16x16:rate=25[count:0]",
		"loop":    "[cam:v]scale=64:48,trim=duration=0.2,loop=loop=-1:size=5[file:0];[cam:v]scale=16:16[count:0]",
	} {
		t.Run(name, func(t *testing.T) {
			g := newGraph(t)
			path := addPath(t, g, "mp4")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			// Cancelled by a second target, at its tenth frame
			n := 0
			_, err := g.AddFrameTarget("count", func(frame.Frame) error {
				if n++; n == 10 {
					cancel()
				}
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, g.Parse(text))
			assert.True(t, g.Run(ctx) == ctx.Err())
			got := decode(t, path)
			require.NotEmpty(t, got)
			assert.GreaterOrEqual(t, len(got[0].at), 9)
			assert.GreaterOrEqual(t, n, 10)
		})
	}

	g := newGraph(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, g.Run(ctx), context.Canceled)
}

// full is a writer which has an error once it's cancelled
type full struct{ ctx context.Context }

func (w full) Write(data []byte) (int, error) {
	if w.ctx.Err() != nil {
		return 0, errors.New("disk is full")
	}
	return len(data), nil
}

// An error from completing the output isn't hidden when it's cancelled
func Test_Run_cancel_fails(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	w, err := writer.NewWriter(full{ctx}, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	_, err = g.AddTarget("file", w, graph.WithProfile(videoProfile(t, "mpeg4", nil)))
	require.NoError(t, err)
	n := 0
	_, err = g.AddFrameTarget("count", func(frame.Frame) error {
		if n++; n == 10 {
			cancel()
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v]split[file:0][count:0]"))
	err = g.Run(ctx)
	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, err == ctx.Err())
	assert.ErrorContains(t, err, "file:")
}

func Test_Run_target_stops(t *testing.T) {
	// The end of an endless graph
	g := graph.New()
	defer g.Close()
	n := 0
	_, err := g.AddFrameTarget("out", func(frame.Frame) error {
		if n++; n == 5 {
			return io.EOF
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=64x48[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.Equal(t, 5, n)

	// An error, which has the target's name
	stop := errors.New("disk full")
	require.NoError(t, g.Remove("out"))
	_, err = g.AddFrameTarget("out", func(frame.Frame) error { return stop })
	require.NoError(t, err)
	require.NoError(t, g.Parse("[testsrc20:0][out:0]"))
	err = g.Run(t.Context())
	require.ErrorIs(t, err, stop)
	assert.ErrorContains(t, err, "out: disk full")
}

// A source's error has its name
func Test_Run_source_error(t *testing.T) {
	data, err := os.ReadFile(samplePath("jfk.wav"))
	require.NoError(t, err)
	fail := errors.New("connection lost")
	r, err := reader.NewReader(io.MultiReader(bytes.NewReader(data[:200000]), failing{fail}))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddSource("net", r)
	require.NoError(t, err)
	got := collect(t, g)
	require.NoError(t, g.Parse("[net:a][out:0]"))
	err = g.Run(t.Context())
	require.ErrorIs(t, err, fail)
	assert.ErrorContains(t, err, "net: ")
	assert.NotEmpty(t, got[0].at)
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

func Test_Run_invalid(t *testing.T) {
	g := newGraph(t)
	require.ErrorIs(t, g.Run(t.Context()), gomedia.ErrBadParameter)
	require.NoError(t, g.Parse("[cam:v]crop@big=99999:99999[out:0]"))
	assert.ErrorContains(t, g.Run(t.Context()), "big: ")
}

////////////////////////////////////////////////////////////////////////////////
// RUNNING AGAIN

func Test_Run_again(t *testing.T) {
	g := newGraph(t)
	got := collect(t, g)
	require.NoError(t, g.Parse("[cam:v]scale@small=64:48[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	n := len(got[0].at)
	require.NotZero(t, n)

	// Edited
	require.NoError(t, g.Node("small").Set("w", "32"))
	require.NoError(t, g.Run(t.Context()))
	assert.Len(t, got[0].at, 2*n)
	assert.Equal(t, 32, got[0].width)

	// A writer is closed by the run
	for i := range 2 {
		path := addPath(t, g, "mp4")
		require.NoError(t, link(t, g, "small:0", "file:0"))
		require.NoError(t, g.Run(t.Context()))
		assert.Len(t, decode(t, path)[0].at, n, i)
	}
	assert.Contains(t, problems(t, g)[0].Message, "the writer is closed")
	assert.ErrorContains(t, g.Run(t.Context()), "the writer is closed")
}

// A source which can't seek can't be read again
func Test_Run_again_seek(t *testing.T) {
	data, err := os.ReadFile(samplePath("jfk.wav"))
	require.NoError(t, err)
	r, err := reader.NewReader(io.MultiReader(bytes.NewReader(data)))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddSource("net", r)
	require.NoError(t, err)
	collect(t, g)
	require.NoError(t, g.Parse("[net:a][out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.ErrorContains(t, g.Run(t.Context()), "net: the source ended")
}

////////////////////////////////////////////////////////////////////////////////
// WHILE IT RUNS

func Test_Run_running(t *testing.T) {
	g := graph.New()
	started := make(chan struct{}, 1)
	_, err := g.AddFrameTarget("out", func(frame.Frame) error {
		select {
		case started <- struct{}{}:
		default:
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2@test=size=64x48,hflip@flip[out:0]"))
	result := make(chan error, 1)
	go func() { result <- g.Run(context.Background()) }()
	<-started

	_, err = g.Validate()
	for name, err := range map[string]error{
		"validate": err,
		"run":      g.Run(t.Context()),
		"parse":    g.Parse("sine,anullsink"),
		"remove":   g.Remove("out"),
		"unlink":   g.Unlink(pad(t, "flip:0"), pad(t, "out:0")),
		"set":      g.Node("test").Set("rate", "5"),
	} {
		assert.ErrorContains(t, err, "the graph is running", name)
	}
	assert.Len(t, g.Schema().Links, 2)
	assert.Equal(t, schema.NodeFilter, g.Node("flip").Type())

	// Closing it stops it
	require.NoError(t, g.Close())
	select {
	case err := <-result:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("the graph didn't stop")
	}
	assert.Empty(t, g.Nodes(), fmt.Sprint(g))
}

// A source which was read to its end, though its target ended before it had
// every frame
func Test_Run_again_ended(t *testing.T) {
	// A few large frames, which are more than the reader's buffer
	path := filepath.Join(t.TempDir(), "large.avi")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("avi"))
	require.NoError(t, err)
	from := graph.New()
	defer from.Close()
	_, err = from.AddTarget("file", w, graph.WithProfile(videoProfile(t, "rawvideo", nil)))
	require.NoError(t, err)
	require.NoError(t, from.Parse("testsrc2=size=640x480:rate=5:duration=1,format=yuv420p[file:0]"))
	require.NoError(t, from.Run(t.Context()))
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	r, err := reader.NewReader(io.MultiReader(bytes.NewReader(data)))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddSource("net", r)
	require.NoError(t, err)
	_, err = g.AddFrameTarget("out", func(frame.Frame) error {
		time.Sleep(100 * time.Millisecond)
		return io.EOF
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[net:v][out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.ErrorContains(t, g.Run(t.Context()), "net: the source ended")
}

// What a profile holds is freed once its writer is closed
func Test_Run_custom_layout(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	path := filepath.Join(t.TempDir(), "out.wav")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("wav"))
	require.NoError(t, err)
	_, err = g.AddTarget("file", w, graph.WithProfile(audioProfile(t, "pcm_s16le", nil)))
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:a]aformat=channel_layouts=2 channels (FR+FL)[file:0]"))
	require.NoError(t, g.Run(t.Context()))
	layout := w.Streams()[0].Par().ChannelLayout()
	assert.Zero(t, layout.NumChannels())
	assert.NotZero(t, decode(t, path)[0].samples)
}

// A function which panics leaves the graph as it is without
func Test_Run_panic(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	_, err := g.AddFrameTarget("out", func(frame.Frame) error { panic("stop") })
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v]null[out:0]"))
	assert.PanicsWithValue(t, "stop", func() { g.Run(t.Context()) })
	_, err = g.Validate()
	assert.NoError(t, err)
	assert.NoError(t, g.Close())
}

// A target which cancels the graph as it ends
func Test_Run_cancel_ends(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	ctx, cancel := context.WithCancel(t.Context())
	_, err := g.AddFrameTarget("out", func(frame.Frame) error {
		cancel()
		return io.EOF
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v]null[out:0]"))
	assert.ErrorIs(t, g.Run(ctx), context.Canceled)
}

// stalling reads data, then waits until it's released
type stalling struct {
	io.Reader
	release chan struct{}
}

func (s stalling) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if n == 0 {
		<-s.release
	}
	return n, err
}

// A target which ended doesn't hold up another, though its source is waiting
func Test_Run_target_ended(t *testing.T) {
	data, err := os.ReadFile(samplePath("jfk.wav"))
	require.NoError(t, err)
	release := make(chan struct{})
	r, err := reader.NewReader(stalling{io.LimitReader(bytes.NewReader(data), 200000), release})
	require.NoError(t, err)
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	_, err = g.AddSource("net", r)
	require.NoError(t, err)
	_, err = g.AddFrameTarget("first", func(frame.Frame) error { return io.EOF })
	require.NoError(t, err)
	var once sync.Once
	defer once.Do(func() { close(release) })
	n, want := 0, 100
	_, err = g.AddFrameTarget("other", func(frame.Frame) error {
		if n++; n == want {
			once.Do(func() { close(release) }) // The source ends once it isn't waiting
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[net:a]anull[first:0];[cam:v]null[other:0]"))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	go func() {
		<-ctx.Done()
		once.Do(func() { close(release) })
	}()
	require.NoError(t, g.Run(ctx))
	assert.GreaterOrEqual(t, n, want)
}

// Cancelling doesn't wait for a target to take every frame
func Test_Run_cancel_slow(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var at time.Time
	_, err := g.AddFrameTarget("out", func(frame.Frame) error {
		if at.IsZero() {
			at = time.Now()
			cancel()
		}
		time.Sleep(200 * time.Millisecond)
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v]split[a][b];[a]nullsink;[b]loop=loop=-1:size=1[out:0]"))
	assert.ErrorIs(t, g.Run(ctx), context.Canceled)
	assert.Less(t, time.Since(at), 4*time.Second)
}

// A filter's file isn't replaced when the encoder can't be opened
func Test_Run_invalid_files(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.log")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	g := newGraph(t)
	require.NoError(t, g.Remove("out"))
	w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"))
	require.NoError(t, err)
	_, err = g.AddTarget("file", w, graph.WithProfile(videoProfile(t, "mpeg4", map[string]any{profile.OptionWidth: uint64(32)})))
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v]split[a][b];[a][b]psnr@stats[file:0]"))
	require.NoError(t, g.Node("stats").Set("stats_file", path))
	require.Error(t, g.Run(t.Context()))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "before", string(data))
}
