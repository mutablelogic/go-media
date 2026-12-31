package player

import (
	"errors"
	"image"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	sdl "github.com/mutablelogic/go-media/sys/sdl3"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// surface is a picture in a format which SDL draws
type surface struct {
	frame  *frame.VideoFrame // has the planes, or nil when Go does
	planes [][]byte
	pitch  []int
	props  sdl.SDL_TextureProperties

	// How it's displayed: the size it is with square pixels, and then whether it's
	// mirrored, and turned by degrees clockwise
	width, height int
	mirrored      bool
	angle         int
}

// converter makes surfaces from frames
type converter struct {
	p010 bool // whether SDL draws 10 bits
	ctx  *ff.SWSContext
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	// How bright white is in SDR, in nits, and the brightest of HDR video which doesn't say
	sdrWhite = 203
	hdrPeak  = 1000
)

// The formats which SDL draws as they are
var formats = map[ff.AVPixelFormat]sdl.SDL_PixelFormat{
	ff.AV_PIX_FMT_YUV420P:  sdl.SDL_PIXELFORMAT_IYUV,
	ff.AV_PIX_FMT_YUVJ420P: sdl.SDL_PIXELFORMAT_IYUV,
	ff.AV_PIX_FMT_NV12:     sdl.SDL_PIXELFORMAT_NV12,
	ff.AV_PIX_FMT_NV21:     sdl.SDL_PIXELFORMAT_NV21,
	ff.AV_PIX_FMT_P010LE:   sdl.SDL_PIXELFORMAT_P010,
	ff.AV_PIX_FMT_YUYV422:  sdl.SDL_PIXELFORMAT_YUY2,
	ff.AV_PIX_FMT_UYVY422:  sdl.SDL_PIXELFORMAT_UYVY,
	ff.AV_PIX_FMT_RGB24:    sdl.SDL_PIXELFORMAT_RGB24,
	ff.AV_PIX_FMT_BGR24:    sdl.SDL_PIXELFORMAT_BGR24,
	ff.AV_PIX_FMT_RGBA:     sdl.SDL_PIXELFORMAT_RGBA32,
	ff.AV_PIX_FMT_BGRA:     sdl.SDL_PIXELFORMAT_BGRA32,
	ff.AV_PIX_FMT_ARGB:     sdl.SDL_PIXELFORMAT_ARGB32,
	ff.AV_PIX_FMT_ABGR:     sdl.SDL_PIXELFORMAT_ABGR32,
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// Close releases a surface
func (s *surface) Close() {
	if s != nil && s.frame != nil {
		s.frame.Close()
		s.frame, s.planes = nil, nil
	}
}

func (c *converter) Close() {
	if c.ctx != nil {
		ff.SWScale_free_context(c.ctx)
		c.ctx = nil
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// surface returns a surface of a frame, which shares its planes when SDL draws them, and
// is otherwise converted
func (c *converter) surface(f *frame.VideoFrame) (*surface, error) {
	s := new(surface)
	s.width, s.height = f.DisplaySize()
	desc := ff.AVUtil_get_pix_fmt_desc(f.PixFmt())
	if desc == nil || ff.AVUtil_pix_fmt_is_hwaccel(f.PixFmt()) {
		return nil, gomedia.ErrNotImplemented.Withf("unsupported pixel format: %v", f.PixFmt())
	}

	format, direct := formats[f.PixFmt()]
	direct = direct && (format != sdl.SDL_PIXELFORMAT_P010 || c.p010)
	yuv := ff.AVUtil_pix_fmt_num_components(f.PixFmt()) == 3 && !ff.AVUtil_pix_fmt_is_rgb(f.PixFmt())
	for i := 0; i < ff.AVUtil_pix_fmt_count_planes(f.PixFmt()); i++ {
		// A flipped picture's rows are in reverse
		direct = direct && f.Linesize(i) > 0
	}
	matrix, known := matrixOf(f)
	switch {
	case yuv && !known:
		// SDL doesn't have its color space
		return s, s.rgb(f)
	case direct:
		if err := s.share(f); err != nil {
			return nil, err
		}
	case yuv:
		format = sdl.SDL_PIXELFORMAT_IYUV
		pixfmt := ff.AV_PIX_FMT_YUV420P
		if c.p010 && desc.Depth() > 8 {
			format, pixfmt = sdl.SDL_PIXELFORMAT_P010, ff.AV_PIX_FMT_P010LE
		}
		if err := c.convert(s, f, pixfmt); err != nil {
			return nil, err
		}
	default:
		return s, s.rgb(f)
	}

	s.props = sdl.SDL_TextureProperties{Format: format, Width: f.Width(), Height: f.Height(), Colorspace: sdl.SDL_COLORSPACE_SRGB}
	if yuv {
		s.props.Colorspace = colorspace(f, matrix)
		if f.ColorTransfer() == ff.AVCOL_TRC_SMPTE2084 {
			s.props.SDRWhitePoint, s.props.HDRHeadroom = sdrWhite, headroom(f)
		}
	}
	for i := 0; i < ff.AVUtil_pix_fmt_count_planes(s.frame.PixFmt()); i++ {
		s.planes = append(s.planes, s.frame.Bytes(i))
		s.pitch = append(s.pitch, s.frame.Linesize(i))
	}
	return s, nil
}

// share makes the surface's frame another reference to a frame
func (s *surface) share(f *frame.VideoFrame) error {
	shared, err := frame.NewVideoFrame(f.Stream())
	if err != nil {
		return err
	} else if err := ff.AVUtil_frame_ref(shared.AVFrame, f.AVFrame); err != nil {
		return errors.Join(err, shared.Close())
	}
	s.frame = shared
	return nil
}

// convert makes the surface's frame one in another pixel format, with the same colors
func (c *converter) convert(s *surface, f *frame.VideoFrame, pixfmt ff.AVPixelFormat) error {
	dst, err := frame.NewVideoFrame(f.Stream())
	if err != nil {
		return err
	}
	if err := ff.AVUtil_frame_copy_props(dst.AVFrame, f.AVFrame); err != nil {
		return errors.Join(err, dst.Close())
	}
	dst.SetPixFmt(pixfmt)
	dst.SetWidth(f.Width())
	dst.SetHeight(f.Height())
	if fullRange(f) {
		dst.SetColorRange(ff.AVCOL_RANGE_JPEG)
	}
	if err := dst.AllocateBuffers(); err != nil {
		return errors.Join(err, dst.Close())
	}
	if c.ctx == nil {
		if c.ctx = ff.SWScale_alloc_context(); c.ctx == nil {
			dst.Close()
			return gomedia.ErrInternalError.With("failed to allocate a scaler")
		}
	}
	if err := ff.SWScale_scale_frame(c.ctx, dst.AVFrame, f.AVFrame, true); err != nil {
		dst.Close()
		return gomedia.ErrNotImplemented.Withf("can't convert %v to %v: %v", f.PixFmt(), pixfmt, err)
	}
	s.frame = dst
	return nil
}

// rgb converts the surface's picture to RGB, for what isn't YUV or has other colors
func (s *surface) rgb(f *frame.VideoFrame) error {
	img, err := f.Image(frame.WithRGB())
	if err != nil {
		return err
	}
	s.props = sdl.SDL_TextureProperties{Width: f.Width(), Height: f.Height(), Colorspace: sdl.SDL_COLORSPACE_SRGB}
	switch img := img.(type) {
	case *frame.RGB24:
		s.props.Format, s.planes, s.pitch = sdl.SDL_PIXELFORMAT_RGB24, [][]byte{img.Pix}, []int{img.Stride}
	case *image.NRGBA:
		s.props.Format, s.planes, s.pitch = sdl.SDL_PIXELFORMAT_RGBA32, [][]byte{img.Pix}, []int{img.Stride}
	default:
		return gomedia.ErrNotImplemented.Withf("unsupported image: %T", img)
	}
	return nil
}

// update sets the pixels of a texture, which was made with the surface's properties
func (s *surface) update(texture *sdl.SDL_Texture) error {
	switch s.props.Format {
	case sdl.SDL_PIXELFORMAT_IYUV:
		return sdl.SDL_UpdateYUVTexture(texture, s.planes[0], s.pitch[0], s.planes[1], s.pitch[1], s.planes[2], s.pitch[2])
	case sdl.SDL_PIXELFORMAT_NV12, sdl.SDL_PIXELFORMAT_NV21, sdl.SDL_PIXELFORMAT_P010:
		return sdl.SDL_UpdateNVTexture(texture, s.planes[0], s.pitch[0], s.planes[1], s.pitch[1])
	default:
		return sdl.SDL_UpdateTexture(texture, s.planes[0], s.pitch[0])
	}
}

// upright returns the size of the surface once it's turned
func (s *surface) upright() (width, height int) {
	if s.angle%180 != 0 {
		return s.height, s.width
	}
	return s.width, s.height
}

func fullRange(f *frame.VideoFrame) bool {
	switch f.PixFmt() {
	case ff.AV_PIX_FMT_YUVJ411P, ff.AV_PIX_FMT_YUVJ420P, ff.AV_PIX_FMT_YUVJ422P, ff.AV_PIX_FMT_YUVJ440P, ff.AV_PIX_FMT_YUVJ444P:
		return true
	}
	return f.ColorRange() == ff.AVCOL_RANGE_JPEG
}

// matrixOf returns the color space of YUV, and whether SDL has it. When it isn't known,
// it's the one for the size, as other players do.
func matrixOf(f *frame.VideoFrame) (sdl.SDL_MatrixCoefficients, bool) {
	switch f.Colorspace() {
	case ff.AVCOL_SPC_BT709:
		return sdl.SDL_MATRIX_COEFFICIENTS_BT709, true
	case ff.AVCOL_SPC_BT470BG, ff.AVCOL_SPC_SMPTE170M:
		return sdl.SDL_MATRIX_COEFFICIENTS_BT601, true
	case ff.AVCOL_SPC_BT2020_NCL:
		return sdl.SDL_MATRIX_COEFFICIENTS_BT2020_NCL, true
	case ff.AVCOL_SPC_UNSPECIFIED:
		if f.Height() < 720 || fullRange(f) {
			return sdl.SDL_MATRIX_COEFFICIENTS_BT601, true
		}
		return sdl.SDL_MATRIX_COEFFICIENTS_BT709, true
	}
	return 0, false
}

// colorspace returns the color space of YUV
func colorspace(f *frame.VideoFrame, matrix sdl.SDL_MatrixCoefficients) sdl.SDL_Colorspace {
	levels, chroma := sdl.SDL_COLOR_RANGE_LIMITED, sdl.SDL_CHROMA_LOCATION_LEFT
	if fullRange(f) {
		levels = sdl.SDL_COLOR_RANGE_FULL
	}
	switch f.ChromaLocation() {
	case ff.AVCHROMA_LOC_CENTER:
		chroma = sdl.SDL_CHROMA_LOCATION_CENTER
	case ff.AVCHROMA_LOC_TOPLEFT:
		chroma = sdl.SDL_CHROMA_LOCATION_TOPLEFT
	}

	// Anything other than PQ is made to look right on an SDR display as it is, which HLG
	// is too
	primaries, transfer := sdl.SDL_COLOR_PRIMARIES_BT709, sdl.SDL_TRANSFER_CHARACTERISTICS_BT709
	if f.ColorTransfer() == ff.AVCOL_TRC_SMPTE2084 {
		primaries, transfer = sdl.SDL_COLOR_PRIMARIES_BT2020, sdl.SDL_TRANSFER_CHARACTERISTICS_PQ
	} else if f.ColorPrimaries() == ff.AVCOL_PRI_BT2020 {
		primaries = sdl.SDL_COLOR_PRIMARIES_BT2020
	}
	return sdl.SDL_DEFINE_COLORSPACE(sdl.SDL_COLOR_TYPE_YCBCR, levels, primaries, transfer, matrix, chroma)
}

// headroom returns how much brighter than white the brightest of HDR video is
func headroom(f *frame.VideoFrame) float32 {
	peak := float64(hdrPeak)
	if light := ff.AVUtil_frame_content_light(f.AVFrame); light != nil {
		if pixel, _ := light.Levels(); pixel > 0 {
			return float32(max(1, float64(pixel)/sdrWhite))
		}
	}
	if display := ff.AVUtil_frame_mastering_display(f.AVFrame); display != nil {
		if _, most, ok := display.Luminance(); ok && most.Num() > 0 && most.Den() > 0 {
			peak = float64(most.Num()) / float64(most.Den())
		}
	}
	return float32(max(1, peak/sdrWhite))
}
