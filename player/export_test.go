package player

import (
	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
)

// Draw draws a frame in a window of a size, and returns what's in it as RGBA, and the
// format it's drawn from
func (p *Player) Draw(f *frame.VideoFrame, mirrored bool, angle, width, height int) ([]byte, string, error) {
	c := converter{p010: p.screen.p010}
	defer c.Close()
	s, err := c.surface(f)
	if err != nil {
		return nil, "", err
	}
	defer s.Close()
	s.mirrored, s.angle = mirrored, angle
	if err := p.screen.set(s); err != nil {
		return nil, "", err
	} else if err := sdl.SDL_SetWindowSize(p.screen.window, width, height); err != nil {
		return nil, "", err
	} else if err := sdl.SDL_SyncWindow(p.screen.window); err != nil {
		return nil, "", err
	} else if err := p.screen.render(); err != nil {
		return nil, "", err
	}
	data, err := p.Pixels()
	return data, sdl.SDL_GetPixelFormatName(s.props.Format), err
}

// Pixels returns what's in the window as RGBA
func (p *Player) Pixels() ([]byte, error) {
	w, h, err := sdl.SDL_GetRenderOutputSize(p.screen.renderer)
	if err != nil {
		return nil, err
	}
	return sdl.SDL_RenderReadPixels(p.screen.renderer, sdl.SDL_Rect{W: w, H: h})
}

// Convert returns a frame's samples as they're given to speakers with some channels
func Convert(f *frame.AudioFrame) (data []byte, channels int, err error) {
	s := speaker{volume: 1}
	defer s.Close()
	if err := s.open(f.SampleRate()); err != nil {
		return nil, 0, err
	}
	data, _, err = s.convert(f)
	return data, s.spec.Channels, err
}
