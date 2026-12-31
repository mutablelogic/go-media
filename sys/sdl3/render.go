package sdl

import (
	"errors"
	"fmt"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#include <SDL3/SDL.h>
#include <stdlib.h>

static SDL_Texture *go_create_texture(SDL_Renderer *renderer, SDL_PixelFormat format, SDL_Colorspace colorspace, int w, int h, float white, float headroom) {
	SDL_PropertiesID props = SDL_CreateProperties();
	if (!props) {
		return NULL;
	}
	SDL_SetNumberProperty(props, SDL_PROP_TEXTURE_CREATE_FORMAT_NUMBER, format);
	SDL_SetNumberProperty(props, SDL_PROP_TEXTURE_CREATE_ACCESS_NUMBER, SDL_TEXTUREACCESS_STREAMING);
	SDL_SetNumberProperty(props, SDL_PROP_TEXTURE_CREATE_WIDTH_NUMBER, w);
	SDL_SetNumberProperty(props, SDL_PROP_TEXTURE_CREATE_HEIGHT_NUMBER, h);
	if (colorspace != SDL_COLORSPACE_UNKNOWN) {
		SDL_SetNumberProperty(props, SDL_PROP_TEXTURE_CREATE_COLORSPACE_NUMBER, colorspace);
	}
	if (white > 0) {
		SDL_SetFloatProperty(props, SDL_PROP_TEXTURE_CREATE_SDR_WHITE_POINT_FLOAT, white);
	}
	if (headroom > 0) {
		SDL_SetFloatProperty(props, SDL_PROP_TEXTURE_CREATE_HDR_HEADROOM_FLOAT, headroom);
	}
	SDL_Texture *texture = SDL_CreateTextureWithProperties(renderer, props);
	SDL_DestroyProperties(props);
	return texture;
}

// go_read_pixels copies what's drawn as RGBA, into w * h * 4 bytes
static bool go_read_pixels(SDL_Renderer *renderer, const SDL_Rect *rect, void *dst) {
	// SDL only reads inside the logical presentation, which leaves out its bars
	int w, h;
	SDL_RendererLogicalPresentation mode;
	if (!SDL_GetRenderLogicalPresentation(renderer, &w, &h, &mode) ||
		!SDL_SetRenderLogicalPresentation(renderer, 0, 0, SDL_LOGICAL_PRESENTATION_DISABLED)) {
		return false;
	}
	SDL_Surface *surface = SDL_RenderReadPixels(renderer, rect);
	if (!SDL_SetRenderLogicalPresentation(renderer, w, h, mode)) {
		SDL_DestroySurface(surface);
		return false;
	}
	if (!surface) {
		return false;
	}
	bool ok = surface->w == rect->w && surface->h == rect->h;
	if (!ok) {
		SDL_SetError("the rectangle isn't all in the output");
	} else {
		ok = SDL_ConvertPixels(surface->w, surface->h, surface->format, surface->pixels, surface->pitch, SDL_PIXELFORMAT_RGBA32, dst, rect->w * 4);
	}
	SDL_DestroySurface(surface);
	return ok;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	SDL_Renderer C.SDL_Renderer
	SDL_Texture  C.SDL_Texture

	SDL_RendererLogicalPresentation C.SDL_RendererLogicalPresentation
	SDL_ScaleMode                   C.SDL_ScaleMode
	SDL_FlipMode                    C.SDL_FlipMode
	SDL_BlendMode                   C.SDL_BlendMode
)

// SDL_FRect is a rectangle, in the units which are drawn in
type SDL_FRect struct {
	X, Y, W, H float32
}

// SDL_TextureProperties is what a texture is made as
type SDL_TextureProperties struct {
	Format        SDL_PixelFormat
	Width, Height int
	Colorspace    SDL_Colorspace // SDL's default for the format when it's unknown

	// For HDR, how bright white is in SDR, and how much brighter than that the brightest
	// is. They're SDL's defaults when they're zero.
	SDRWhitePoint, HDRHeadroom float32
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	SDL_LOGICAL_PRESENTATION_DISABLED  SDL_RendererLogicalPresentation = C.SDL_LOGICAL_PRESENTATION_DISABLED
	SDL_LOGICAL_PRESENTATION_STRETCH   SDL_RendererLogicalPresentation = C.SDL_LOGICAL_PRESENTATION_STRETCH
	SDL_LOGICAL_PRESENTATION_LETTERBOX SDL_RendererLogicalPresentation = C.SDL_LOGICAL_PRESENTATION_LETTERBOX // Fits, with bars
	SDL_LOGICAL_PRESENTATION_OVERSCAN  SDL_RendererLogicalPresentation = C.SDL_LOGICAL_PRESENTATION_OVERSCAN  // Fills, and is cropped

	SDL_SCALEMODE_NEAREST SDL_ScaleMode = C.SDL_SCALEMODE_NEAREST
	SDL_SCALEMODE_LINEAR  SDL_ScaleMode = C.SDL_SCALEMODE_LINEAR // The default

	SDL_BLENDMODE_NONE                SDL_BlendMode = C.SDL_BLENDMODE_NONE                // Replaces what's there
	SDL_BLENDMODE_BLEND               SDL_BlendMode = C.SDL_BLENDMODE_BLEND               // Over it, which is the default with alpha
	SDL_BLENDMODE_BLEND_PREMULTIPLIED SDL_BlendMode = C.SDL_BLENDMODE_BLEND_PREMULTIPLIED // As that, for colors which are multiplied by their alpha

	SDL_FLIP_NONE       SDL_FlipMode = C.SDL_FLIP_NONE
	SDL_FLIP_HORIZONTAL SDL_FlipMode = C.SDL_FLIP_HORIZONTAL // Left to right
	SDL_FLIP_VERTICAL   SDL_FlipMode = C.SDL_FLIP_VERTICAL
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - RENDERERS

// SDL_CreateRenderer makes the renderer of a window, with a name such as "metal" or
// "software", or empty for the best one
func SDL_CreateRenderer(window *SDL_Window, name string) (*SDL_Renderer, error) {
	var cName *C.char
	if name != "" {
		cName = C.CString(name)
		defer C.free(unsafe.Pointer(cName))
	}
	var renderer *C.SDL_Renderer
	if err := try(func() bool {
		renderer = C.SDL_CreateRenderer((*C.SDL_Window)(window), cName)
		return renderer != nil
	}); err != nil {
		return nil, err
	}
	return (*SDL_Renderer)(renderer), nil
}

// SDL_DestroyRenderer destroys a renderer and its textures
func SDL_DestroyRenderer(renderer *SDL_Renderer) {
	C.SDL_DestroyRenderer((*C.SDL_Renderer)(renderer))
}

func SDL_GetRendererName(renderer *SDL_Renderer) string {
	return C.GoString(C.SDL_GetRendererName((*C.SDL_Renderer)(renderer)))
}

// SDL_SetRenderVSync draws at every interval of the display's refresh, or at any time
// when it's zero
func SDL_SetRenderVSync(renderer *SDL_Renderer, interval int) error {
	return try(func() bool { return bool(C.SDL_SetRenderVSync((*C.SDL_Renderer)(renderer), C.int(interval))) })
}

// SDL_GetRenderOutputSize returns the size which is drawn to, in pixels
func SDL_GetRenderOutputSize(renderer *SDL_Renderer) (width, height int, err error) {
	var w, h C.int
	err = try(func() bool { return bool(C.SDL_GetRenderOutputSize((*C.SDL_Renderer)(renderer), &w, &h)) })
	return int(w), int(h), err
}

// SDL_SetRenderLogicalPresentation sets the size to draw in, and how that fits the output
func SDL_SetRenderLogicalPresentation(renderer *SDL_Renderer, width, height int, mode SDL_RendererLogicalPresentation) error {
	return try(func() bool {
		return bool(C.SDL_SetRenderLogicalPresentation((*C.SDL_Renderer)(renderer), C.int(width), C.int(height), C.SDL_RendererLogicalPresentation(mode)))
	})
}

// SDL_SetRenderDrawColor sets the color which SDL_RenderClear uses
func SDL_SetRenderDrawColor(renderer *SDL_Renderer, r, g, b, a uint8) error {
	return try(func() bool {
		return bool(C.SDL_SetRenderDrawColor((*C.SDL_Renderer)(renderer), C.Uint8(r), C.Uint8(g), C.Uint8(b), C.Uint8(a)))
	})
}

func SDL_RenderClear(renderer *SDL_Renderer) error {
	return try(func() bool { return bool(C.SDL_RenderClear((*C.SDL_Renderer)(renderer))) })
}

// SDL_RenderTexture draws part of a texture to a rectangle, or all of it, or to all of
// the output, when they're nil
func SDL_RenderTexture(renderer *SDL_Renderer, texture *SDL_Texture, src, dst *SDL_FRect) error {
	s, d := src.c(), dst.c()
	return try(func() bool {
		return bool(C.SDL_RenderTexture((*C.SDL_Renderer)(renderer), (*C.SDL_Texture)(texture), s, d))
	})
}

// SDL_RenderTextureRotated draws as SDL_RenderTexture does, flipped, and then with the
// rectangle turned around its center, by an angle in degrees clockwise
func SDL_RenderTextureRotated(renderer *SDL_Renderer, texture *SDL_Texture, src, dst *SDL_FRect, angle float64, flip SDL_FlipMode) error {
	s, d := src.c(), dst.c()
	return try(func() bool {
		return bool(C.SDL_RenderTextureRotated((*C.SDL_Renderer)(renderer), (*C.SDL_Texture)(texture), s, d, C.double(angle), nil, C.SDL_FlipMode(flip)))
	})
}

// SDL_RenderPresent shows what was drawn. Everything is drawn again for the next.
func SDL_RenderPresent(renderer *SDL_Renderer) error {
	return try(func() bool { return bool(C.SDL_RenderPresent((*C.SDL_Renderer)(renderer))) })
}

// SDL_RenderReadPixels returns what was drawn in part of the output, before it's shown,
// as rows of red, green, blue and alpha. The rectangle is in pixels of the output, which
// has the bars of a logical presentation too. It's slow.
func SDL_RenderReadPixels(renderer *SDL_Renderer, rect SDL_Rect) ([]byte, error) {
	width, height, err := SDL_GetRenderOutputSize(renderer)
	if err != nil {
		return nil, err
	} else if rect.X < 0 || rect.Y < 0 || rect.W <= 0 || rect.H <= 0 || rect.W > width-rect.X || rect.H > height-rect.Y {
		return nil, errors.New("the rectangle isn't all in the output")
	}
	data := make([]byte, rect.W*rect.H*4)
	r := C.SDL_Rect{C.int(rect.X), C.int(rect.Y), C.int(rect.W), C.int(rect.H)}
	if err := try(func() bool {
		return bool(C.go_read_pixels((*C.SDL_Renderer)(renderer), &r, unsafe.Pointer(&data[0])))
	}); err != nil {
		return nil, err
	}
	return data, nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - TEXTURES

// SDL_CreateTextureWithProperties makes a texture whose pixels are updated often. It
// returns an error when the renderer doesn't have the format: Metal has P010, but OpenGL
// and the software renderer don't
func SDL_CreateTextureWithProperties(renderer *SDL_Renderer, props SDL_TextureProperties) (*SDL_Texture, error) {
	var texture *C.SDL_Texture
	if err := try(func() bool {
		texture = C.go_create_texture((*C.SDL_Renderer)(renderer), C.SDL_PixelFormat(props.Format), C.SDL_Colorspace(props.Colorspace),
			C.int(props.Width), C.int(props.Height), C.float(props.SDRWhitePoint), C.float(props.HDRHeadroom))
		return texture != nil
	}); err != nil {
		return nil, err
	}
	return (*SDL_Texture)(texture), nil
}

func SDL_DestroyTexture(texture *SDL_Texture) {
	C.SDL_DestroyTexture((*C.SDL_Texture)(texture))
}

func SDL_SetTextureScaleMode(texture *SDL_Texture, mode SDL_ScaleMode) error {
	return try(func() bool {
		return bool(C.SDL_SetTextureScaleMode((*C.SDL_Texture)(texture), C.SDL_ScaleMode(mode)))
	})
}

// SDL_SetTextureBlendMode sets how a texture is drawn over what's there
func SDL_SetTextureBlendMode(texture *SDL_Texture, mode SDL_BlendMode) error {
	return try(func() bool {
		return bool(C.SDL_SetTextureBlendMode((*C.SDL_Texture)(texture), C.SDL_BlendMode(mode)))
	})
}

// Format returns the pixel format of a texture
func (t *SDL_Texture) Format() SDL_PixelFormat {
	return SDL_PixelFormat(t.format)
}

// Size returns the size of a texture, in pixels
func (t *SDL_Texture) Size() (width, height int) {
	return int(t.w), int(t.h)
}

// SDL_UpdateTexture sets all the pixels of a texture whose format has one plane, from
// rows which are pitch bytes apart
func SDL_UpdateTexture(texture *SDL_Texture, pixels []byte, pitch int) error {
	if texture == nil {
		return errors.New("the texture is nil")
	}
	width, height := texture.Size()
	row := 0
	switch texture.Format() {
	case SDL_PIXELFORMAT_YUY2, SDL_PIXELFORMAT_UYVY:
		row = (width + 1) / 2 * 4
	case SDL_PIXELFORMAT_RGB24, SDL_PIXELFORMAT_BGR24:
		row = width * 3
	case SDL_PIXELFORMAT_RGBA32, SDL_PIXELFORMAT_BGRA32, SDL_PIXELFORMAT_ARGB32, SDL_PIXELFORMAT_ABGR32:
		row = width * 4
	default:
		return fmt.Errorf("%s doesn't have one plane, or isn't supported", SDL_GetPixelFormatName(texture.Format()))
	}
	if err := checkRows("pixels", pixels, pitch, row, height); err != nil {
		return err
	}
	return try(func() bool {
		return bool(C.SDL_UpdateTexture((*C.SDL_Texture)(texture), nil, unsafe.Pointer(&pixels[0]), C.int(pitch)))
	})
}

// SDL_UpdateYUVTexture sets all the pixels of a texture which is IYUV
func SDL_UpdateYUVTexture(texture *SDL_Texture, y []byte, yPitch int, u []byte, uPitch int, v []byte, vPitch int) error {
	if texture == nil {
		return errors.New("the texture is nil")
	} else if texture.Format() != SDL_PIXELFORMAT_IYUV {
		return fmt.Errorf("the texture is %s", SDL_GetPixelFormatName(texture.Format()))
	}
	width, height := texture.Size()
	if err := errors.Join(
		checkRows("y", y, yPitch, width, height),
		checkRows("u", u, uPitch, (width+1)/2, (height+1)/2),
		checkRows("v", v, vPitch, (width+1)/2, (height+1)/2),
	); err != nil {
		return err
	}
	return try(func() bool {
		return bool(C.SDL_UpdateYUVTexture((*C.SDL_Texture)(texture), nil, (*C.Uint8)(&y[0]), C.int(yPitch), (*C.Uint8)(&u[0]), C.int(uPitch), (*C.Uint8)(&v[0]), C.int(vPitch)))
	})
}

// SDL_UpdateNVTexture sets all the pixels of a texture which is NV12, NV21 or P010
func SDL_UpdateNVTexture(texture *SDL_Texture, y []byte, yPitch int, uv []byte, uvPitch int) error {
	if texture == nil {
		return errors.New("the texture is nil")
	}
	size := 1
	switch texture.Format() {
	case SDL_PIXELFORMAT_NV12, SDL_PIXELFORMAT_NV21:
	case SDL_PIXELFORMAT_P010:
		size = 2
	default:
		return fmt.Errorf("the texture is %s", SDL_GetPixelFormatName(texture.Format()))
	}
	width, height := texture.Size()
	if err := errors.Join(
		checkRows("y", y, yPitch, width*size, height),
		checkRows("uv", uv, uvPitch, (width+1)/2*2*size, (height+1)/2),
	); err != nil {
		return err
	}
	return try(func() bool {
		return bool(C.SDL_UpdateNVTexture((*C.SDL_Texture)(texture), nil, (*C.Uint8)(&y[0]), C.int(yPitch), (*C.Uint8)(&uv[0]), C.int(uvPitch)))
	})
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (r *SDL_FRect) c() *C.SDL_FRect {
	if r == nil {
		return nil
	}
	return &C.SDL_FRect{C.float(r.X), C.float(r.Y), C.float(r.W), C.float(r.H)}
}
