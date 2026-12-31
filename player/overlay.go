package player

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ass "github.com/mutablelogic/go-media/sys/libass"
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// overlay draws subtitles over the picture. It's only used on the main thread, and has
// what one reader needs, so another is made for the next.
type overlay struct {
	// What's drawn, and where
	texture *sdl.SDL_Texture
	dst     sdl.SDL_FRect

	// What that's of
	layout  layout
	track   *track
	caption *caption // or nil for text

	// For text, once there is some
	library  *ass.ASS_Library
	renderer *ass.ASS_Renderer
	fonts    int // how many it's been given
	texts    map[*track]*lines
}

// lines is the text which libass has been given
type lines struct {
	track *ass.ASS_Track
	added int
	edits int
	plain bool // it wasn't ASS
}

// layout is where the picture is in the window, in pixels
type layout struct {
	width, height int           // of the window
	video         sdl.SDL_FRect // upright
	stored        image.Point   // the size of the picture before it's scaled, or zeros
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// How long a subtitle which has no end is given, as libass needs one
	forever = 1000 * time.Hour

	// The styles of text which doesn't come with any, as libass needs a header, which are
	// those which FFmpeg gives what it converts
	defaultHeader = `[Script Info]
ScriptType: v4.00+
PlayResX: 384
PlayResY: 288
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,16,&Hffffff,&Hffffff,&H0,&H0,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`

	// Video which is at most this high may not have square pixels
	maxSDHeight = 576
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func (o *overlay) Close() {
	o.clear()
	for _, l := range o.texts {
		ass.Ass_free_track(l.track)
	}
	if o.renderer != nil {
		ass.Ass_renderer_done(o.renderer)
	}
	if o.library != nil {
		ass.Ass_library_done(o.library)
	}
	*o = overlay{}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// clear forgets what's drawn, and returns whether there was anything
func (o *overlay) clear() bool {
	had := o.texture != nil
	if had {
		sdl.SDL_DestroyTexture(o.texture)
	}
	o.texture, o.track, o.caption = nil, nil, nil
	return had
}

// update draws the subtitles which are shown at a position, and returns whether they've
// changed
func (o *overlay) update(renderer *sdl.SDL_Renderer, s *subtitles, pos time.Duration, at layout) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tracks[s.shown]
	if t == nil {
		return o.clear(), nil
	}
	moved := o.layout != at
	o.layout = at
	if c := t.caption(pos); c != nil {
		if c == o.caption && !moved {
			return false, nil
		}
		o.clear()
		o.track, o.caption = t, c
		return true, o.drawCaption(renderer, c)
	}
	if len(t.texts) == 0 {
		return o.clear(), nil
	}

	// Text
	l, err := o.lines(s, t)
	if err != nil {
		return false, err
	}
	o.place(l.plain)
	first, change := ass.Ass_render_frame(o.renderer, l.track, pos)
	if change == 0 && o.track == t && o.caption == nil {
		return false, nil
	}
	had := o.clear()
	o.track = t
	img := compose(first)
	if img == nil {
		return had, nil
	}
	o.dst = sdl.SDL_FRect{X: float32(img.Rect.Min.X), Y: float32(img.Rect.Min.Y), W: float32(img.Rect.Dx()), H: float32(img.Rect.Dy())}
	return true, o.load(renderer, img)
}

// render draws them in the window
func (o *overlay) render(renderer *sdl.SDL_Renderer) error {
	if o.texture == nil {
		return nil
	}
	return sdl.SDL_RenderTexture(renderer, o.texture, nil, &o.dst)
}

// load makes the texture
func (o *overlay) load(renderer *sdl.SDL_Renderer, img *image.RGBA) error {
	var err error
	props := sdl.SDL_TextureProperties{Format: sdl.SDL_PIXELFORMAT_RGBA32, Width: img.Rect.Dx(), Height: img.Rect.Dy(), Colorspace: sdl.SDL_COLORSPACE_SRGB}
	if o.texture, err = sdl.SDL_CreateTextureWithProperties(renderer, props); err != nil {
		return err
	} else if err := sdl.SDL_SetTextureBlendMode(o.texture, sdl.SDL_BLENDMODE_BLEND_PREMULTIPLIED); err != nil {
		return err
	}
	return sdl.SDL_UpdateTexture(o.texture, img.Pix, img.Stride)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - PICTURES

func (o *overlay) drawCaption(renderer *sdl.SDL_Renderer, c *caption) error {
	var box image.Rectangle
	for _, b := range c.rects {
		box = box.Union(b.rect)
	}
	img := image.NewRGBA(box)
	for _, b := range c.rects {
		if err := b.draw(img); err != nil {
			return err
		}
	}
	o.dst = o.layout.place(c.width, c.height, box)
	return o.load(renderer, img)
}

// place returns where a picture is in the window, from where it is in a video of a size
func (l layout) place(width, height int, box image.Rectangle) sdl.SDL_FRect {
	if width <= 0 || height <= 0 {
		width, height = 720, 576 // As DVB says it is when it doesn't
	}
	width, height = max(width, box.Max.X), max(height, box.Max.Y)
	x, y := l.video.W/float32(width), l.video.H/float32(height)

	// The black bars of a film may have been cut off, after the subtitles were made
	top := l.video.Y
	if height > maxSDHeight && math.Abs(float64(x/y)-1) > 0.01 {
		y = x
		top += (l.video.H - float32(height)*y) / 2
	}
	dst := sdl.SDL_FRect{
		X: l.video.X + float32(box.Min.X)*x, Y: top + float32(box.Min.Y)*y,
		W: float32(box.Dx()) * x, H: float32(box.Dy()) * y,
	}

	// The window may not have the bars
	dst.Y = max(0, min(dst.Y, float32(l.height)-dst.H))
	return dst
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - TEXT

// lines gives libass what it doesn't have of a track's text, and any fonts
func (o *overlay) lines(s *subtitles, t *track) (*lines, error) {
	if o.library == nil {
		if o.library = ass.Ass_library_init(); o.library == nil {
			return nil, gomedia.ErrInternalError.With("failed to allocate libass")
		}
		o.texts = make(map[*track]*lines)
	}
	first := o.renderer == nil
	if first {
		if o.renderer = ass.Ass_renderer_init(o.library); o.renderer == nil {
			return nil, gomedia.ErrInternalError.With("failed to make a renderer of subtitles")
		}
	}
	if first || o.fonts < len(s.fonts) {
		for i, font := range s.fonts[o.fonts:] {
			ass.Ass_add_font(o.library, fmt.Sprint("font", o.fonts+i), font)
		}
		o.fonts = len(s.fonts)
		ass.Ass_set_fonts(o.renderer, "", "sans-serif", ass.ASS_FONTPROVIDER_AUTODETECT, "")
	}

	l := o.texts[t]
	if l == nil {
		l = &lines{track: ass.Ass_new_track(o.library), edits: t.edits}
		if l.track == nil {
			return nil, gomedia.ErrInternalError.With("failed to allocate subtitles")
		}
		o.texts[t] = l
		header := t.header
		if header == "" {
			header = defaultHeader
		}
		ass.Ass_process_codec_private(l.track, []byte(header))
		ass.Ass_set_check_readorder(l.track, false)

		// FFmpeg says so in what it converts
		l.plain = t.header == "" || strings.Contains(t.header, "Script generated by FFmpeg")
		if l.plain {
			// It's only that lines may break in worse places when it isn't available
			_ = ass.Ass_track_set_feature(l.track, ass.ASS_FEATURE_WRAP_UNICODE, true)
		}
	}
	if l.edits != t.edits {
		ass.Ass_flush_events(l.track)
		l.added, l.edits = 0, t.edits
	}
	for ; l.added < len(t.texts); l.added++ {
		v := t.texts[l.added]
		ass.Ass_process_chunk(l.track, fmt.Sprint(l.added, ",", v.line), v.start, min(v.end-v.start, forever))
	}
	return l, nil
}

// place sets where text is drawn. Its effects are in proportion to the video as it's
// stored, and so are its letters when the pixels aren't square, but not when it's plain.
func (o *overlay) place(plain bool) {
	at := o.layout
	stored := at.stored
	if plain {
		stored = image.Point{}
	}
	top, left := round(at.video.Y), round(at.video.X)
	ass.Ass_set_storage_size(o.renderer, stored.X, stored.Y)
	ass.Ass_set_frame_size(o.renderer, at.width, at.height)
	ass.Ass_set_margins(o.renderer, top, at.height-top-round(at.video.H), left, at.width-left-round(at.video.W))
}

// compose draws libass's images into one, or returns nil when there are none
func compose(first *ass.ASS_Image) *image.RGBA {
	var box image.Rectangle
	for i := first; i != nil; i = i.Next() {
		box = box.Union(bounds(i))
	}
	if box.Empty() {
		return nil
	}
	dst := image.NewRGBA(box)
	for i := first; i != nil; i = i.Next() {
		rect := bounds(i)
		if rect.Empty() {
			continue
		}
		r, g, b, a := i.Color()
		data, stride := i.Bitmap()
		for y := range rect.Dy() {
			row := dst.Pix[dst.PixOffset(rect.Min.X, rect.Min.Y+y):]
			for x, cover := range data[y*stride:][:rect.Dx()] {
				if cover > 0 {
					over(row[x*4:x*4+4], uint32(r), uint32(g), uint32(b), (uint32(cover)*uint32(a)+127)/255)
				}
			}
		}
	}
	return dst
}

func bounds(i *ass.ASS_Image) image.Rectangle {
	x, y := i.Dst()
	w, h := i.Size()
	return image.Rect(x, y, x+w, y+h)
}

func round(v float32) int {
	return int(math.Round(float64(v)))
}
