package player_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	player "github.com/mutablelogic/go-media/player"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

////////////////////////////////////////////////////////////////////////////////
// MAIN THREAD

const media = "../etc/test/"

var calls = make(chan func())

// TestMain runs the tests with no screen or speakers, and what they ask for on the main
// thread. The drivers are from the environment, as closing a player forgets SDL's hints.
func TestMain(m *testing.M) {
	for name, value := range map[string]string{
		sdl.SDL_HINT_VIDEO_DRIVER: "dummy", sdl.SDL_HINT_AUDIO_DRIVER: "dummy", sdl.SDL_HINT_RENDER_DRIVER: "software",
		sdl.SDL_HINT_NO_SIGNAL_HANDLERS: "1",
	} {
		if err := os.Setenv(name, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	result := make(chan int)
	go func() { result <- m.Run() }()
	for {
		select {
		case fn := <-calls:
			fn()
		case code := <-result:
			os.Exit(code)
		}
	}
}

// onMain calls a function on the main thread, and returns its error
func onMain(fn func() error) error {
	result := make(chan error, 1)
	calls <- func() { result <- fn() }
	return <-result
}

// newPlayer returns a player which is closed after the test
func newPlayer(t *testing.T, opt ...player.Opt) *player.Player {
	t.Helper()
	var p *player.Player
	require.NoError(t, onMain(func() (err error) { p, err = player.New(opt...); return err }))
	t.Cleanup(func() { assert.NoError(t, onMain(p.Close)) })
	require.Equal(t, "dummy", sdl.SDL_GetCurrentVideoDriver())
	require.Equal(t, "dummy", sdl.SDL_GetCurrentAudioDriver())
	return p
}

func open(t *testing.T, name string, opt ...reader.Opt) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), name, opt...)
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

// play plays a reader, and returns how long it took
func play(t *testing.T, p *player.Player, r *reader.Reader, streams ...int) (time.Duration, error) {
	start := time.Now()
	err := onMain(func() error { return p.Play(t.Context(), r, streams...) })
	return time.Since(start), err
}

////////////////////////////////////////////////////////////////////////////////
// TESTS

func Test_New(t *testing.T) {
	_, err := player.New()
	assert.ErrorIs(t, err, gomedia.ErrBadParameter, "not on the main thread")
	for _, volume := range []float64{-0.1, 1.1} {
		assert.Error(t, onMain(func() error { _, err := player.New(player.WithVolume(volume)); return err }))
	}
	p := newPlayer(t, player.WithVolume(0.5), player.WithTitle("test"), player.WithFullscreen())
	assert.Equal(t, 0.5, p.Volume())
	assert.Error(t, onMain(func() error { _, err := player.New(); return err }), "there's one already")
	assert.Error(t, p.Close(), "not on the main thread")
	assert.ErrorIs(t, p.Seek(0), gomedia.ErrNotImplemented)
	assert.Error(t, p.SetVolume(2))
	assert.Error(t, p.Frame(nil))
}

// A file with video and sound takes as long as it is, and so does either of them
func Test_Play(t *testing.T) {
	p := newPlayer(t)
	r := open(t, media+"sample.mp4")
	length := r.Duration()
	took, err := play(t, p, r)
	require.NoError(t, err)
	assert.Greater(t, took, length-600*time.Millisecond)
	assert.Less(t, took, length+3*time.Second, "a slow machine takes longer to start and finish")
	assert.InDelta(t, length.Seconds(), p.Position().Seconds(), 0.2)
}

func Test_Play_errors(t *testing.T) {
	p := newPlayer(t)
	r := open(t, media+"sample.mp4")
	_, err := play(t, p, nil)
	assert.Error(t, err)
	_, err = play(t, p, r, 99)
	assert.ErrorIs(t, err, gomedia.ErrNotFound)
	_, err = play(t, p, r, 0, 0)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	assert.Error(t, p.Play(t.Context(), r), "not on the main thread")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, onMain(func() error { return p.Play(ctx, r) }), context.Canceled)
}

// A live stream which isn't being sent has a playlist, but not those which it names
func Test_Play_offline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live.m3u8" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n1.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2000\n2.m3u8\n")
	}))
	defer server.Close()
	_, err := play(t, newPlayer(t), open(t, server.URL+"/live.m3u8"))
	assert.ErrorIs(t, err, gomedia.ErrNotFound)
	assert.ErrorContains(t, err, "no streams")
}

// Sound without video, and its controls from another goroutine
func Test_Controls(t *testing.T) {
	p := newPlayer(t)
	r := open(t, media+"sample.mp3")
	done := make(chan error, 1)
	go func() { _, err := play(t, p, r); done <- err }()
	require.Eventually(t, func() bool { return p.Position() > 300*time.Millisecond }, 5*time.Second, 5*time.Millisecond)

	p.Pause(true)
	assert.True(t, p.Paused())
	pos := p.Position()
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, pos, p.Position())
	require.NoError(t, p.SetVolume(0.2))
	p.SetFullscreen(true)
	p.SetFullscreen(false)

	// It stays paused, and then goes on from there
	to := r.Duration() - time.Second
	require.NoError(t, p.Seek(to))
	time.Sleep(200 * time.Millisecond)
	assert.InDelta(t, to.Seconds(), p.Position().Seconds(), 0.1)
	p.Pause(false)
	start := time.Now()
	require.NoError(t, <-done)
	assert.InDelta(t, 1, time.Since(start).Seconds(), 0.5)
	assert.Equal(t, 0.2, p.Volume())
}

// Closing the window stops, and isn't an error. Cancelling is.
func Test_Stop(t *testing.T) {
	p := newPlayer(t)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	err := onMain(func() error { return p.Play(ctx, open(t, media+"sample.mp4")) })
	assert.ErrorIs(t, err, context.Canceled)

	bad := errors.New("bad")
	assert.ErrorIs(t, onMain(func() error { return p.Run(t.Context(), func(context.Context) error { return bad }) }), bad)
	assert.NoError(t, onMain(func() error { return p.Run(t.Context(), func(context.Context) error { return nil }) }))
	assert.Error(t, onMain(func() error { return p.Run(t.Context(), nil) }))
}

// A graph's frames, whose sources are filters
func Test_Run_graph(t *testing.T) {
	p := newPlayer(t)
	g := graph.New()
	defer g.Close()
	_, err := g.AddFilter("video", "testsrc2", schema.Option{Name: "duration", Value: "1"}, schema.Option{Name: "size", Value: "320x240"})
	require.NoError(t, err)
	_, err = g.AddFilter("audio", "sine", schema.Option{Name: "duration", Value: "1"})
	require.NoError(t, err)
	_, err = g.AddFrameTarget("player", p.Frame)
	require.NoError(t, err)
	require.NoError(t, g.Link(schema.Pad{Node: "video", Pad: "0"}, schema.Pad{Node: "player", Pad: "0"}))
	require.NoError(t, g.Link(schema.Pad{Node: "audio", Pad: "0"}, schema.Pad{Node: "player", Pad: "1"}))
	start := time.Now()
	require.NoError(t, onMain(func() error { return p.Run(t.Context(), g.Run) }))
	assert.InDelta(t, 1, time.Since(start).Seconds(), 0.6)
}

// One stream of each type is played
func Test_Frame_streams(t *testing.T) {
	p := newPlayer(t)
	r := open(t, media+"streams.mkv")
	err := onMain(func() error {
		return p.Run(t.Context(), func(ctx context.Context) error {
			decoder, err := reader.NewDecoder(p.Frame)
			if err != nil {
				return err
			}
			for i, s := range r.Streams() {
				if r.CheckDecoder(i) == nil {
					if err := decoder.Add(i); err != nil {
						return fmt.Errorf("%v: %w", s, err)
					}
				}
			}
			return r.Decode(ctx, nil, decoder)
		})
	})
	assert.Error(t, err)
}

// The video from a phone, and a photo, which is one picture
func Test_Play_rotated(t *testing.T) {
	p := newPlayer(t)
	for _, name := range []string{"rotated.mp4", "sample.jpg", "sample.png"} {
		_, err := play(t, p, open(t, media+name))
		assert.NoError(t, err, name)
	}
}

// Closing the window is one event, so what's played next isn't stopped too
func Test_Close_window(t *testing.T) {
	newPlayer(t)
	assert.Equal(t, "0", sdl.SDL_GetHint(sdl.SDL_HINT_QUIT_ON_LAST_WINDOW_CLOSE))
}

// The last video's picture isn't left when there's only sound
func Test_Play_next(t *testing.T) {
	p := newPlayer(t)
	black := func() bool {
		var data []byte
		require.NoError(t, onMain(func() (err error) { data, err = p.Pixels(); return err }))
		require.NotEmpty(t, data)
		for i, v := range data {
			if i%4 != 3 && v != 0 {
				return false
			}
		}
		return true
	}
	_, err := play(t, p, open(t, media+"sample.jpg"))
	require.NoError(t, err)
	assert.False(t, black())
	r := open(t, media+"sample.mp3")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	assert.ErrorIs(t, onMain(func() error { return p.Play(ctx, r) }), context.DeadlineExceeded)
	assert.True(t, black())
}

// Sound which is before the first picture can be gone back to
func Test_Seek_sound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "late.mkv")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	video, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	g := graph.New()
	_, err = g.AddTarget("out", w, graph.WithProfile(video), graph.WithProfile(audio))
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=d=3:s=160x90,format=yuv420p,setpts=PTS+2/TB[out:0];sine=d=5[out:1]"))
	require.NoError(t, g.Run(t.Context()))
	require.NoError(t, g.Close())

	r := open(t, path)
	stream, ok := r.FirstStream(profile.Video)
	require.True(t, ok)
	require.InDelta(t, 2, r.StartTime(stream).Seconds(), 0.1)
	p := newPlayer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- onMain(func() error { return p.Play(ctx, r) }) }()
	require.Eventually(t, func() bool { return p.Position() > 100*time.Millisecond }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, p.Seek(3*time.Second))
	require.Eventually(t, func() bool { return p.Position() > 3100*time.Millisecond }, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, p.Seek(0))
	var at time.Duration
	require.Eventually(t, func() bool { at = p.Position(); return at > 0 }, 5*time.Second, 5*time.Millisecond)
	assert.Less(t, at, time.Second)
	cancel()
	assert.ErrorIs(t, <-done, context.Canceled)
}
