package sdl_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"runtime"
	"testing"
	"time"

	// Packages
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	// Namespace imports
	. "github.com/mutablelogic/go-media/sys/sdl3"
)

////////////////////////////////////////////////////////////////////////////////
// MAIN THREAD

func init() {
	runtime.LockOSThread()
}

var calls = make(chan func())

// TestMain runs the tests with no screen or speakers, and SDL on the main thread
func TestMain(m *testing.M) {
	for name, value := range map[string]string{
		SDL_HINT_VIDEO_DRIVER: "dummy", SDL_HINT_AUDIO_DRIVER: "dummy", SDL_HINT_RENDER_DRIVER: "software",
	} {
		os.Unsetenv(name)
		if err := SDL_SetHint(name, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := SDL_Init(SDL_INIT_VIDEO | SDL_INIT_AUDIO); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	result := make(chan int)
	go func() { result <- m.Run() }()
	for {
		select {
		case fn := <-calls:
			fn()
		case code := <-result:
			SDL_Quit()
			os.Exit(code)
		}
	}
}

// onMain runs a test on the main thread, with its failures reported from its own
// goroutine, as FailNow has to be
func onMain(t *testing.T, fn func(t require.TestingT)) {
	t.Helper()
	r := new(recorder)
	done := make(chan struct{})
	calls <- func() {
		defer close(done)
		defer func() {
			if v := recover(); v != nil && v != r {
				panic(v)
			}
		}()
		fn(r)
	}
	<-done
	for _, text := range r.errors {
		t.Error(text)
	}
}

type recorder struct{ errors []string }

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}
func (r *recorder) FailNow() { panic(r) }

// open returns a window with a renderer, and a function which closes them
func open(t require.TestingT, w, h int) (*SDL_Window, *SDL_Renderer, func()) {
	window, err := SDL_CreateWindow("test", w, h, SDL_WINDOW_RESIZABLE)
	require.NoError(t, err)
	renderer, err := SDL_CreateRenderer(window, "")
	require.NoError(t, err)
	return window, renderer, func() {
		SDL_DestroyRenderer(renderer)
		SDL_DestroyWindow(window)
	}
}

////////////////////////////////////////////////////////////////////////////////
// TESTS

func Test_Core(t *testing.T) {
	major, _, _ := SDL_GetVersion()
	assert.Equal(t, 3, major)
	assert.Equal(t, SDL_INIT_VIDEO|SDL_INIT_AUDIO, SDL_WasInit(SDL_INIT_VIDEO|SDL_INIT_AUDIO))
	assert.Equal(t, "dummy", SDL_GetCurrentVideoDriver())
	assert.Equal(t, "dummy", SDL_GetCurrentAudioDriver())
	assert.Positive(t, SDL_GetTicks())
	onMain(t, func(t require.TestingT) { assert.True(t, SDL_IsMainThread()) })
}

func Test_Window(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		window, renderer, done := open(t, 320, 240)
		defer done()
		assert.Equal(t, "software", SDL_GetRendererName(renderer))
		assert.NotZero(t, SDL_GetWindowID(window))
		assert.NotZero(t, SDL_GetWindowFlags(window)&SDL_WINDOW_RESIZABLE)
		assert.NoError(t, SDL_SetWindowTitle(window, "título"))
		assert.Equal(t, "título", SDL_GetWindowTitle(window))
		assert.NoError(t, SDL_SetWindowSize(window, 400, 300))
		assert.NoError(t, SDL_SetWindowAspectRatio(window, 4./3, 4./3))
		w, h, err := SDL_GetWindowSize(window)
		assert.NoError(t, err)
		assert.Equal(t, [2]int{400, 300}, [2]int{w, h})
		w, h, err = SDL_GetWindowSizeInPixels(window)
		assert.NoError(t, err)
		assert.Equal(t, [2]int{400, 300}, [2]int{w, h})
		assert.Equal(t, float32(1), SDL_GetWindowPixelDensity(window))
		display, err := SDL_GetDisplayForWindow(window)
		require.NoError(t, err)
		primary, err := SDL_GetPrimaryDisplay()
		require.NoError(t, err)
		assert.Equal(t, primary, display)
		bounds, err := SDL_GetDisplayUsableBounds(display)
		assert.NoError(t, err)
		assert.Positive(t, bounds.W*bounds.H)
	})
}

func Test_Error(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		_, _, err := SDL_GetWindowSize(nil)
		assert.ErrorContains(t, err, "window")
		window, renderer, done := open(t, 32, 32)
		defer done()
		_ = window
		_, err = SDL_CreateTextureWithProperties(renderer, SDL_TextureProperties{Format: SDL_PIXELFORMAT_RGBA32})
		assert.Error(t, err)
	})
	_, err := SDL_OpenAudioDeviceStream(SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK, SDL_AudioSpec{})
	assert.Error(t, err)
}

// rows returns rows of a repeated value, with some bytes after each, and their pitch
func rows(value []byte, width, height int) ([]byte, int) {
	const extra = 8
	row := append(bytes.Repeat(value, width/len(value)), make([]byte, extra)...)
	return bytes.Repeat(row, height), width + extra
}

// Each format is drawn as the color it has, which is red, in the BT.709 color space for
// YUV: its Y is 63, U is 102 and V is 240
func Test_Texture(t *testing.T) {
	const w, h = 64, 48
	yuv := func(texture *SDL_Texture) error {
		y, yPitch := rows([]byte{63}, w, h)
		u, uPitch := rows([]byte{102}, w/2, h/2)
		v, vPitch := rows([]byte{240}, w/2, h/2)
		return SDL_UpdateYUVTexture(texture, y, yPitch, u, uPitch, v, vPitch)
	}
	nv := func(luma, chroma []byte) func(*SDL_Texture) error {
		return func(texture *SDL_Texture) error {
			y, yPitch := rows(luma, w*len(luma), h)
			uv, uvPitch := rows(chroma, w/2*len(chroma), h/2)
			return SDL_UpdateNVTexture(texture, y, yPitch, uv, uvPitch)
		}
	}
	packed := func(size int, value ...byte) func(*SDL_Texture) error {
		return func(texture *SDL_Texture) error {
			pixels, pitch := rows(value, w*size, h)
			return SDL_UpdateTexture(texture, pixels, pitch)
		}
	}
	for _, test := range []struct {
		format SDL_PixelFormat
		space  SDL_Colorspace
		update func(*SDL_Texture) error
	}{
		{SDL_PIXELFORMAT_IYUV, SDL_COLORSPACE_BT709_LIMITED, yuv},
		{SDL_PIXELFORMAT_NV12, SDL_COLORSPACE_BT709_LIMITED, nv([]byte{63}, []byte{102, 240})},
		{SDL_PIXELFORMAT_NV21, SDL_COLORSPACE_BT709_LIMITED, nv([]byte{63}, []byte{240, 102})},
		{SDL_PIXELFORMAT_YUY2, SDL_COLORSPACE_BT709_LIMITED, packed(2, 63, 102, 63, 240)},
		{SDL_PIXELFORMAT_UYVY, SDL_COLORSPACE_BT709_LIMITED, packed(2, 102, 63, 240, 63)},
		{SDL_PIXELFORMAT_RGB24, SDL_COLORSPACE_UNKNOWN, packed(3, 255, 0, 0)},
		{SDL_PIXELFORMAT_BGR24, SDL_COLORSPACE_UNKNOWN, packed(3, 0, 0, 255)},
		{SDL_PIXELFORMAT_RGBA32, SDL_COLORSPACE_UNKNOWN, packed(4, 255, 0, 0, 255)},
		{SDL_PIXELFORMAT_BGRA32, SDL_COLORSPACE_UNKNOWN, packed(4, 0, 0, 255, 255)},
		{SDL_PIXELFORMAT_ARGB32, SDL_COLORSPACE_UNKNOWN, packed(4, 255, 255, 0, 0)},
		{SDL_PIXELFORMAT_ABGR32, SDL_COLORSPACE_UNKNOWN, packed(4, 255, 0, 0, 255)},
	} {
		t.Run(SDL_GetPixelFormatName(test.format), func(t *testing.T) {
			onMain(t, func(t require.TestingT) {
				_, renderer, done := open(t, w, h)
				defer done()
				texture, err := SDL_CreateTextureWithProperties(renderer, SDL_TextureProperties{Format: test.format, Width: w, Height: h, Colorspace: test.space})
				require.NoError(t, err)
				defer SDL_DestroyTexture(texture)
				assert.Equal(t, test.format, texture.Format())
				require.NoError(t, test.update(texture))
				require.NoError(t, SDL_RenderClear(renderer))
				require.NoError(t, SDL_RenderTexture(renderer, texture, nil, nil))
				pixels, err := SDL_RenderReadPixels(renderer, SDL_Rect{w / 2, h / 2, 1, 1})
				require.NoError(t, err)
				assert.InDeltaSlice(t, []byte{255, 0, 0, 255}, pixels, 4)
				assert.NoError(t, SDL_RenderPresent(renderer))
			})
		})
	}
}

// What's too small isn't read, and another format's planes aren't taken
func Test_Texture_invalid(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		_, renderer, done := open(t, 64, 48)
		defer done()
		// The last chroma sample of an odd size is for one pixel
		yuv, err := SDL_CreateTextureWithProperties(renderer, SDL_TextureProperties{Format: SDL_PIXELFORMAT_IYUV, Width: 33, Height: 17})
		require.NoError(t, err)
		y, c := make([]byte, 33*17), make([]byte, 17*9)
		assert.NoError(t, SDL_UpdateYUVTexture(yuv, y, 33, c, 17, c, 17))
		assert.Error(t, SDL_UpdateYUVTexture(yuv, y[1:], 33, c, 17, c, 17))
		assert.Error(t, SDL_UpdateYUVTexture(yuv, y, 33, c, 17, c[1:], 17))
		assert.Error(t, SDL_UpdateYUVTexture(yuv, y, 32, c, 17, c, 17))
		assert.Error(t, SDL_UpdateYUVTexture(yuv, nil, 33, nil, 17, nil, 17))
		assert.Error(t, SDL_UpdateNVTexture(yuv, y, 33, y, 34))
		assert.Error(t, SDL_UpdateTexture(yuv, make([]byte, 10000), 200))
		assert.Error(t, SDL_UpdateTexture(nil, nil, 0))

		// Not every renderer has every format
		_, err = SDL_CreateTextureWithProperties(renderer, SDL_TextureProperties{Format: SDL_PIXELFORMAT_P010, Width: 64, Height: 48})
		assert.Error(t, err)

		_, err = SDL_RenderReadPixels(renderer, SDL_Rect{60, 0, 10, 10})
		assert.Error(t, err)
	})
}

// A picture with alpha is drawn over what's there, where it's put
func Test_Texture_over(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		_, renderer, done := open(t, 64, 48)
		defer done()
		texture, err := SDL_CreateTextureWithProperties(renderer, SDL_TextureProperties{Format: SDL_PIXELFORMAT_RGBA32, Width: 8, Height: 8})
		require.NoError(t, err)
		require.NoError(t, SDL_SetRenderDrawColor(renderer, 0, 0, 200, 255))
		for i, white := range []byte{255, 128} {
			// The second is multiplied by its alpha
			if i == 1 {
				require.NoError(t, SDL_SetTextureBlendMode(texture, SDL_BLENDMODE_BLEND_PREMULTIPLIED))
			}
			pixels, pitch := rows([]byte{white, white, white, 128}, 8*4, 8)
			require.NoError(t, SDL_UpdateTexture(texture, pixels, pitch))
			require.NoError(t, SDL_RenderClear(renderer))
			require.NoError(t, SDL_RenderTexture(renderer, texture, nil, &SDL_FRect{16, 16, 16, 16}))
			got, err := SDL_RenderReadPixels(renderer, SDL_Rect{8, 24, 16, 1})
			require.NoError(t, err)
			assert.InDeltaSlice(t, []byte{0, 0, 200, 255}, got[:4], 2)
			assert.InDeltaSlice(t, []byte{128, 128, 228, 255}, got[len(got)-4:], 3)
		}
	})
}

// Video keeps its shape in a window of another, with bars beside it
func Test_Letterbox(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		_, renderer, done := open(t, 100, 50)
		defer done()
		texture, err := SDL_CreateTextureWithProperties(renderer, SDL_TextureProperties{Format: SDL_PIXELFORMAT_RGB24, Width: 20, Height: 20})
		require.NoError(t, err)
		require.NoError(t, SDL_SetTextureScaleMode(texture, SDL_SCALEMODE_NEAREST))
		require.NoError(t, SDL_UpdateTexture(texture, bytes.Repeat([]byte{255}, 1200), 60))
		require.NoError(t, SDL_SetRenderLogicalPresentation(renderer, 20, 20, SDL_LOGICAL_PRESENTATION_LETTERBOX))
		require.NoError(t, SDL_RenderClear(renderer))
		require.NoError(t, SDL_RenderTexture(renderer, texture, nil, nil))
		got, err := SDL_RenderReadPixels(renderer, SDL_Rect{0, 25, 100, 1})
		require.NoError(t, err)

		// Reading leaves the letterbox as it was, for what's drawn next
		require.NoError(t, SDL_RenderClear(renderer))
		require.NoError(t, SDL_RenderTexture(renderer, texture, nil, nil))
		again, err := SDL_RenderReadPixels(renderer, SDL_Rect{0, 25, 100, 1})
		require.NoError(t, err)
		assert.Equal(t, got, again)
		for x, want := range map[int]byte{10: 0, 50: 255, 90: 0} {
			assert.Equal(t, want, got[x*4], x)
		}
	})
}

func Test_Colorspace(t *testing.T) {
	assert.Equal(t, SDL_COLORSPACE_BT709_LIMITED, SDL_DEFINE_COLORSPACE(SDL_COLOR_TYPE_YCBCR, SDL_COLOR_RANGE_LIMITED,
		SDL_COLOR_PRIMARIES_BT709, SDL_TRANSFER_CHARACTERISTICS_BT709, SDL_MATRIX_COEFFICIENTS_BT709, SDL_CHROMA_LOCATION_LEFT))
	assert.Equal(t, SDL_COLORSPACE_SRGB, SDL_DEFINE_COLORSPACE(SDL_COLOR_TYPE_RGB, SDL_COLOR_RANGE_FULL,
		SDL_COLOR_PRIMARIES_BT709, SDL_TRANSFER_CHARACTERISTICS_SRGB, 0, SDL_CHROMA_LOCATION_NONE))
}

// The queue goes down as it's played, from any goroutine
func Test_Audio(t *testing.T) {
	spec := SDL_AudioSpec{SDL_AUDIO_F32, 2, 48000}
	assert.Equal(t, 8, spec.FrameSize())
	stream, err := SDL_OpenAudioDeviceStream(SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK, spec)
	require.NoError(t, err)
	defer SDL_DestroyAudioStream(stream)
	_, frames, err := SDL_GetAudioDeviceFormat(SDL_AUDIO_DEVICE_DEFAULT_PLAYBACK)
	require.NoError(t, err)
	assert.Positive(t, frames)

	assert.True(t, SDL_AudioStreamDevicePaused(stream))
	second := make([]byte, 48000*spec.FrameSize())
	require.NoError(t, SDL_PutAudioStreamData(stream, second))
	require.NoError(t, SDL_PutAudioStreamData(stream, nil))
	queued, err := SDL_GetAudioStreamQueued(stream)
	require.NoError(t, err)
	assert.Equal(t, len(second), queued)

	require.NoError(t, SDL_SetAudioStreamGain(stream, 0.5))
	gain, err := SDL_GetAudioStreamGain(stream)
	require.NoError(t, err)
	assert.Equal(t, float32(0.5), gain)

	require.NoError(t, SDL_ResumeAudioStreamDevice(stream))
	assert.Eventually(t, func() bool {
		n, err := SDL_GetAudioStreamQueued(stream)
		return err == nil && n > 0 && n < len(second)
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, SDL_PauseAudioStreamDevice(stream))
	require.NoError(t, SDL_FlushAudioStream(stream))
	require.NoError(t, SDL_ClearAudioStream(stream))
	queued, err = SDL_GetAudioStreamQueued(stream)
	require.NoError(t, err)
	assert.Zero(t, queued)

	require.NoError(t, SDL_SetAudioStreamFormat(stream, SDL_AudioSpec{SDL_AUDIO_S16, 1, 44100}))
	require.NoError(t, SDL_PutAudioStreamData(stream, make([]byte, 882)))
}

// Another goroutine wakes the main thread
func Test_Event(t *testing.T) {
	kind, err := SDL_RegisterEvents(1)
	require.NoError(t, err)
	assert.Error(t, SDL_PushEvent(SDL_EVENT_QUIT, 0))
	onMain(t, func(t require.TestingT) {
		for ok := true; ok; {
			_, ok = SDL_PollEvent()
		}
		start := time.Now()
		_, ok := SDL_WaitEventTimeout(20 * time.Millisecond)
		assert.False(t, ok)
		assert.GreaterOrEqual(t, time.Since(start), 19*time.Millisecond)

		go func() {
			time.Sleep(20 * time.Millisecond)
			SDL_PushEvent(kind, -42)
		}()
		event, ok := SDL_WaitEventTimeout(10 * time.Second)
		require.True(t, ok)
		assert.Equal(t, kind, event.Type())
		assert.Equal(t, int32(-42), event.Code())
		assert.Zero(t, event.WindowID())
		key, _, _ := event.Key()
		assert.Zero(t, key)
	})
}

// A wait of any length waits
func Test_Event_forever(t *testing.T) {
	kind, err := SDL_RegisterEvents(1)
	require.NoError(t, err)
	onMain(t, func(t require.TestingT) {
		for ok := true; ok; {
			_, ok = SDL_PollEvent()
		}
		go func() {
			time.Sleep(50 * time.Millisecond)
			SDL_PushEvent(kind, 1)
		}()
		event, ok := SDL_WaitEventTimeout(math.MaxInt64)
		require.True(t, ok)
		assert.Equal(t, kind, event.Type())
	})
}

// The wheel's direction is that it's turned in, however the system scrolls
func Test_Event_wheel(t *testing.T) {
	event := func(flipped uint32) *SDL_Event {
		var e SDL_Event
		binary.NativeEndian.PutUint32(e[0:], uint32(SDL_EVENT_MOUSE_WHEEL))
		binary.NativeEndian.PutUint32(e[16:], 7)
		binary.NativeEndian.PutUint32(e[24:], math.Float32bits(1))
		binary.NativeEndian.PutUint32(e[28:], math.Float32bits(-2))
		binary.NativeEndian.PutUint32(e[32:], flipped)
		return &e
	}
	x, y := event(0).Wheel()
	assert.Equal(t, []float32{1, -2}, []float32{x, y})
	x, y = event(1).Wheel()
	assert.Equal(t, []float32{-1, 2}, []float32{x, y})
	assert.Equal(t, SDL_WindowID(7), event(0).WindowID())
}

// An event has its window's id once that has gone
func Test_Event_destroyed(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		window, _, done := open(t, 64, 48)
		id := SDL_GetWindowID(window)
		err := SDL_SetWindowSize(window, 100, 80)
		done()
		require.NoError(t, err)
		var resized bool
		for {
			event, ok := SDL_WaitEventTimeout(50 * time.Millisecond)
			if !ok {
				break
			}
			resized = resized || (event.Type() == SDL_EVENT_WINDOW_RESIZED && event.WindowID() == id)
		}
		assert.True(t, resized)
	})
}

func Test_Event_window(t *testing.T) {
	onMain(t, func(t require.TestingT) {
		window, _, done := open(t, 64, 48)
		defer done()
		require.NoError(t, SDL_SetWindowSize(window, 100, 80))
		var resized bool
		for {
			event, ok := SDL_WaitEventTimeout(100 * time.Millisecond)
			if !ok {
				break
			}
			if event.Type() == SDL_EVENT_WINDOW_RESIZED {
				resized = resized || event.WindowID() == SDL_GetWindowID(window)
			}
		}
		assert.True(t, resized)
	})
}
