package libass_test

import (
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	// Packages
	libass "github.com/mutablelogic/go-media/sys/libass"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const (
	width, height = 640, 360

	header = `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,sans-serif,32,&H000000FF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`
)

// newRenderer returns a library and its renderer, which are freed after the test
func newRenderer(t *testing.T) (*libass.ASS_Library, *libass.ASS_Renderer) {
	t.Helper()
	library := libass.Ass_library_init()
	require.NotNil(t, library)
	t.Cleanup(func() { libass.Ass_library_done(library) })
	renderer := libass.Ass_renderer_init(library)
	require.NotNil(t, renderer)
	t.Cleanup(func() { libass.Ass_renderer_done(renderer) })
	libass.Ass_set_frame_size(renderer, width, height)
	libass.Ass_set_storage_size(renderer, width, height)
	libass.Ass_set_fonts(renderer, "", "sans-serif", libass.ASS_FONTPROVIDER_AUTODETECT, "")
	return library, renderer
}

// drawn returns the area which images cover, and how many pixels are red, as the text is
func drawn(img *libass.ASS_Image) (area image.Rectangle, red int) {
	for ; img != nil; img = img.Next() {
		w, h := img.Size()
		x, y := img.Dst()
		r, g, b, a := img.Color()
		data, stride := img.Bitmap()
		for row := range h {
			for col := range w {
				if data[row*stride+col] < 128 || a < 128 {
					continue
				}
				area = area.Union(image.Rect(x+col, y+row, x+col+1, y+row+1))
				if r == 255 && g == 0 && b == 0 {
					red++
				}
			}
		}
	}
	return area, red
}

func Test_Version(t *testing.T) {
	major, minor, _ := libass.Ass_library_version()
	assert.Equal(t, 0, major)
	assert.GreaterOrEqual(t, minor, 17)
}

// A file's subtitle is drawn at its time, in its color, at the bottom
func Test_Read(t *testing.T) {
	library, renderer := newRenderer(t)
	track, err := libass.Ass_read_memory(library, []byte(header+"Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,Hello\n"))
	require.NoError(t, err)
	defer libass.Ass_free_track(track)
	assert.Equal(t, 1, track.Events())

	for i, at := range []time.Duration{0, 1500 * time.Millisecond, 3500 * time.Millisecond} {
		img, _ := libass.Ass_render_frame(renderer, track, at)
		assert.Equal(t, i == 1, img != nil, "%v", at)
	}
	img, change := libass.Ass_render_frame(renderer, track, 2*time.Second)
	assert.NotZero(t, change)
	area, red := drawn(img)
	assert.Greater(t, red, 100)
	assert.True(t, area.In(image.Rect(0, height*2/3, width, height)), "%v", area)
	assert.InDelta(t, width/2, (area.Min.X+area.Max.X)/2, 5)

	_, change = libass.Ass_render_frame(renderer, track, 2100*time.Millisecond)
	assert.Zero(t, change)

	_, err = libass.Ass_read_memory(library, nil)
	assert.Error(t, err)
	_, err = libass.Ass_read_memory(library, []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"))
	assert.Error(t, err)
}

// Subtitles are added one at a time, as a decoder has them, and again after a seek
func Test_Chunks(t *testing.T) {
	library, renderer := newRenderer(t)
	track := libass.Ass_new_track(library)
	require.NotNil(t, track)
	defer libass.Ass_free_track(track)
	libass.Ass_process_codec_private(track, []byte(header))
	add := func() { libass.Ass_process_chunk(track, "7,0,Default,,0,0,0,,Hello", time.Second, time.Second) }
	add()
	add()
	libass.Ass_process_chunk(track, "", 0, 0)
	assert.Equal(t, 1, track.Events())
	img, _ := libass.Ass_render_frame(renderer, track, 1500*time.Millisecond)
	_, red := drawn(img)
	assert.NotZero(t, red)

	libass.Ass_flush_events(track)
	assert.Zero(t, track.Events())
	img, _ = libass.Ass_render_frame(renderer, track, 1500*time.Millisecond)
	assert.Nil(t, img)
	add()
	assert.Equal(t, 1, track.Events())
	libass.Ass_set_check_readorder(track, false)
	add()
	assert.Equal(t, 2, track.Events())
}

// The text is larger when it's asked for, and stays off black bars, unless they're used
func Test_Size(t *testing.T) {
	library, renderer := newRenderer(t)
	track, err := libass.Ass_read_memory(library, []byte(header+"Dialogue: 0,0:00:00.00,0:00:03.00,Default,,0,0,0,,Hello\n"))
	require.NoError(t, err)
	defer libass.Ass_free_track(track)
	draw := func() image.Rectangle {
		img, _ := libass.Ass_render_frame(renderer, track, time.Second)
		area, _ := drawn(img)
		return area
	}
	before := draw()
	libass.Ass_set_font_scale(renderer, 2)
	assert.InDelta(t, 2, float64(draw().Dx())/float64(before.Dx()), 0.2)
	libass.Ass_set_font_scale(renderer, 1)

	libass.Ass_set_pixel_aspect(renderer, 1)
	libass.Ass_set_margins(renderer, 60, 60, 0, 0)
	assert.LessOrEqual(t, draw().Max.Y, height-60)
	libass.Ass_set_use_margins(renderer, true)
	libass.Ass_set_margins(renderer, 50, 50, 0, 0)
	assert.Greater(t, draw().Max.Y, height-50)
}

func Test_Features(t *testing.T) {
	library, _ := newRenderer(t)
	track := libass.Ass_new_track(library)
	require.NotNil(t, track)
	defer libass.Ass_free_track(track)
	assert.NoError(t, libass.Ass_track_set_feature(track, libass.ASS_FEATURE_WHOLE_TEXT_LAYOUT, true))
	assert.Error(t, libass.Ass_track_set_feature(track, 99, true))
}

// Without the system's fonts, and one which isn't a font, nothing is drawn
func Test_Fonts(t *testing.T) {
	library, renderer := newRenderer(t)
	libass.Ass_set_extract_fonts(library, true)
	libass.Ass_set_fonts_dir(library, t.TempDir())
	libass.Ass_add_font(library, "bad", []byte("not a font"))
	libass.Ass_add_font(library, "empty", nil)
	libass.Ass_set_fonts(renderer, "", "", libass.ASS_FONTPROVIDER_NONE, "")
	track, err := libass.Ass_read_memory(library, []byte(header+"Dialogue: 0,0:00:00.00,0:00:03.00,Default,,0,0,0,,Hello\n"))
	require.NoError(t, err)
	defer libass.Ass_free_track(track)
	img, _ := libass.Ass_render_frame(renderer, track, time.Second)
	_, red := drawn(img)
	assert.Zero(t, red)
	libass.Ass_clear_fonts(library)
	libass.Ass_set_fonts_dir(library, "")
	libass.Ass_set_fonts(renderer, "", "sans-serif", libass.ASS_FONTPROVIDER_AUTODETECT, "")
	img, _ = libass.Ass_render_frame(renderer, track, time.Second)
	_, red = drawn(img)
	assert.NotZero(t, red)
}

// Libraries are used at once, each by one goroutine
func Test_Libraries(t *testing.T) {
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 200 {
				library, n := libass.Ass_library_init(), 0
				libass.Ass_set_message_cb(library, func(int, string) { n++ })
				renderer := libass.Ass_renderer_init(library)
				assert.NotZero(t, n)
				libass.Ass_renderer_done(renderer)
				libass.Ass_library_done(library)
			}
		})
	}
	wg.Wait()
}

func Test_Messages(t *testing.T) {
	library := libass.Ass_library_init()
	require.NotNil(t, library)
	defer libass.Ass_library_done(library)
	var got []string
	libass.Ass_set_message_cb(library, func(level int, message string) {
		assert.GreaterOrEqual(t, level, 0)
		got = append(got, message)
	})
	renderer := libass.Ass_renderer_init(library)
	require.NotNil(t, renderer)
	defer libass.Ass_renderer_done(renderer)
	assert.Contains(t, strings.ToLower(strings.Join(got, "\n")), "libass")

	n := len(got)
	libass.Ass_set_message_cb(library, nil)
	_, err := libass.Ass_read_memory(library, []byte("nothing"))
	assert.Error(t, err)
	assert.Len(t, got, n)
}
