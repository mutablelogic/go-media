package player

import (
	"image"
	"time"

	// Packages
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// screen is the window which pictures are drawn in. It's only used on the main thread.
type screen struct {
	window   *sdl.SDL_Window
	renderer *sdl.SDL_Renderer
	texture  *sdl.SDL_Texture
	props    sdl.SDL_TextureProperties // of the texture

	// How the texture is drawn
	width, height int
	mirrored      bool
	angle         int

	overlay overlay // drawn over it

	shown bool
	p010  bool
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// The window's size when there are no pictures
	defaultWidth, defaultHeight = 640, 360
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// newScreen makes a window, which isn't shown until there's something to play
func newScreen(title string) (*screen, error) {
	s := new(screen)
	var err error
	s.window, err = sdl.SDL_CreateWindow(title, defaultWidth, defaultHeight, sdl.SDL_WINDOW_HIDDEN|sdl.SDL_WINDOW_RESIZABLE|sdl.SDL_WINDOW_HIGH_PIXEL_DENSITY)
	if err != nil {
		return nil, err
	}
	if s.renderer, err = sdl.SDL_CreateRenderer(s.window, ""); err != nil {
		s.Close()
		return nil, err
	}

	// It's drawn with the display's refresh when it can be. Not every renderer can.
	_ = sdl.SDL_SetRenderVSync(s.renderer, 1)

	// Whether it has 10 bits is only known by trying, with a color space, as SDL's default
	// for the format isn't one which it draws
	props := sdl.SDL_TextureProperties{Format: sdl.SDL_PIXELFORMAT_P010, Width: 16, Height: 16, Colorspace: sdl.SDL_COLORSPACE_BT2020_LIMITED}
	if texture, err := sdl.SDL_CreateTextureWithProperties(s.renderer, props); err == nil {
		sdl.SDL_DestroyTexture(texture)
		s.p010 = true
	}
	return s, nil
}

func (s *screen) Close() {
	s.overlay.Close()
	if s.renderer != nil {
		sdl.SDL_DestroyRenderer(s.renderer)
	}
	if s.window != nil {
		sdl.SDL_DestroyWindow(s.window)
	}
	*s = screen{}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// set makes a surface the picture which is drawn, and shows the window the first time
func (s *screen) set(pic *surface) error {
	if err := s.load(pic); err != nil {
		// Not every renderer has every color space
		if pic.frame == nil {
			return err
		} else if err := pic.rgb(pic.frame); err != nil {
			return err
		} else if err := s.load(pic); err != nil {
			return err
		}
	}
	width, height := pic.upright()
	s.width, s.height, s.mirrored, s.angle = width, height, pic.mirrored, pic.angle
	return s.show(width, height)
}

// load sets the texture's pixels, with another texture when it isn't the same kind
func (s *screen) load(pic *surface) error {
	if s.texture == nil || s.props != pic.props {
		texture, err := sdl.SDL_CreateTextureWithProperties(s.renderer, pic.props)
		if err != nil {
			return err
		}
		if s.texture != nil {
			sdl.SDL_DestroyTexture(s.texture)
		}
		s.texture, s.props = texture, pic.props
	}
	return pic.update(s.texture)
}

// show shows the window the first time, at a size which fits the display
func (s *screen) show(width, height int) error {
	if s.shown {
		return nil
	}
	if display, err := sdl.SDL_GetPrimaryDisplay(); err == nil {
		if bounds, err := sdl.SDL_GetDisplayUsableBounds(display); err == nil {
			width, height = fit(width, height, bounds.W*9/10, bounds.H*9/10)
		}
	}
	if err := sdl.SDL_SetWindowSize(s.window, width, height); err != nil {
		return err
	}
	s.shown = true
	return sdl.SDL_ShowWindow(s.window)
}

// draw draws the picture, or black when there isn't one, and shows it
func (s *screen) draw() error {
	if err := s.render(); err != nil {
		return err
	}
	return sdl.SDL_RenderPresent(s.renderer)
}

func (s *screen) render() error {
	if err := sdl.SDL_SetRenderDrawColor(s.renderer, 0, 0, 0, 255); err != nil {
		return err
	} else if err := sdl.SDL_RenderClear(s.renderer); err != nil {
		return err
	}
	if s.texture != nil {
		at, err := s.layout()
		if err != nil {
			return err
		}

		// It's turned around its center, so it's given the size from before that
		dst := at.video
		if s.angle%180 != 0 {
			dst.X, dst.Y = dst.X+(dst.W-dst.H)/2, dst.Y+(dst.H-dst.W)/2
			dst.W, dst.H = dst.H, dst.W
		}
		flip := sdl.SDL_FLIP_NONE
		if s.mirrored {
			flip = sdl.SDL_FLIP_HORIZONTAL
		}
		if err := sdl.SDL_RenderTextureRotated(s.renderer, s.texture, nil, &dst, float64(s.angle), flip); err != nil {
			return err
		}
	}
	return s.overlay.render(s.renderer)
}

// layout returns where the picture is: the largest which fits, in the middle. Without
// one, it's the whole window.
func (s *screen) layout() (layout, error) {
	outW, outH, err := sdl.SDL_GetRenderOutputSize(s.renderer)
	if err != nil {
		return layout{}, err
	}
	at := layout{width: outW, height: outH, video: sdl.SDL_FRect{W: float32(outW), H: float32(outH)}}
	if s.texture != nil {
		w, h := scale(s.width, s.height, outW, outH)
		at.video = sdl.SDL_FRect{X: (float32(outW) - w) / 2, Y: (float32(outH) - h) / 2, W: w, H: h}
		at.stored = image.Pt(s.props.Width, s.props.Height)
		if s.angle%180 != 0 {
			at.stored = image.Pt(s.props.Height, s.props.Width)
		}
	}
	return at, nil
}

// subtitle draws the subtitles at a position, and returns whether they've changed
func (s *screen) subtitle(subs *subtitles, pos time.Duration) (bool, error) {
	at, err := s.layout()
	if err != nil {
		return false, err
	}
	return s.overlay.update(s.renderer, subs, pos, at)
}

// clear forgets the picture and subtitles
func (s *screen) clear() {
	s.overlay.Close()
	if s.texture != nil {
		sdl.SDL_DestroyTexture(s.texture)
		s.texture = nil
	}
}

func (s *screen) fullscreen() bool {
	return sdl.SDL_GetWindowFlags(s.window)&sdl.SDL_WINDOW_FULLSCREEN != 0
}

// scale returns the largest size which fits, with the same shape
func scale(width, height, maxWidth, maxHeight int) (w, h float32) {
	ratio := min(float32(maxWidth)/float32(width), float32(maxHeight)/float32(height))
	return float32(width) * ratio, float32(height) * ratio
}

// fit returns a size, made smaller when it doesn't fit
func fit(width, height, maxWidth, maxHeight int) (int, int) {
	if width <= maxWidth && height <= maxHeight {
		return width, height
	}
	w, h := scale(width, height, maxWidth, maxHeight)
	return max(1, int(w)), max(1, int(h))
}
