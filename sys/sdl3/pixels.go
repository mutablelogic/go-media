package sdl

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#include <SDL3/SDL.h>

static SDL_Colorspace go_colorspace(int type, int range, int primaries, int transfer, int matrix, int chroma) {
	return (SDL_Colorspace)SDL_DEFINE_COLORSPACE(type, range, primaries, transfer, matrix, chroma);
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	SDL_PixelFormat C.SDL_PixelFormat
	SDL_Colorspace  C.SDL_Colorspace

	SDL_ColorType               C.SDL_ColorType
	SDL_ColorRange              C.SDL_ColorRange
	SDL_ColorPrimaries          C.SDL_ColorPrimaries
	SDL_TransferCharacteristics C.SDL_TransferCharacteristics
	SDL_MatrixCoefficients      C.SDL_MatrixCoefficients
	SDL_ChromaLocation          C.SDL_ChromaLocation
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// The names with "32" are in the order of their bytes
const (
	SDL_PIXELFORMAT_UNKNOWN SDL_PixelFormat = C.SDL_PIXELFORMAT_UNKNOWN
	SDL_PIXELFORMAT_IYUV    SDL_PixelFormat = C.SDL_PIXELFORMAT_IYUV // Planes of Y, U and V, as FFmpeg's yuv420p
	SDL_PIXELFORMAT_NV12    SDL_PixelFormat = C.SDL_PIXELFORMAT_NV12 // Planes of Y, and of U and V
	SDL_PIXELFORMAT_NV21    SDL_PixelFormat = C.SDL_PIXELFORMAT_NV21 // Planes of Y, and of V and U
	SDL_PIXELFORMAT_P010    SDL_PixelFormat = C.SDL_PIXELFORMAT_P010 // As NV12, with 10 bits in the top of 16
	SDL_PIXELFORMAT_YUY2    SDL_PixelFormat = C.SDL_PIXELFORMAT_YUY2 // As FFmpeg's yuyv422
	SDL_PIXELFORMAT_UYVY    SDL_PixelFormat = C.SDL_PIXELFORMAT_UYVY
	SDL_PIXELFORMAT_RGB24   SDL_PixelFormat = C.SDL_PIXELFORMAT_RGB24
	SDL_PIXELFORMAT_BGR24   SDL_PixelFormat = C.SDL_PIXELFORMAT_BGR24
	SDL_PIXELFORMAT_RGBA32  SDL_PixelFormat = C.SDL_PIXELFORMAT_RGBA32
	SDL_PIXELFORMAT_BGRA32  SDL_PixelFormat = C.SDL_PIXELFORMAT_BGRA32
	SDL_PIXELFORMAT_ARGB32  SDL_PixelFormat = C.SDL_PIXELFORMAT_ARGB32
	SDL_PIXELFORMAT_ABGR32  SDL_PixelFormat = C.SDL_PIXELFORMAT_ABGR32
)

const (
	SDL_COLORSPACE_UNKNOWN        SDL_Colorspace = C.SDL_COLORSPACE_UNKNOWN
	SDL_COLORSPACE_SRGB           SDL_Colorspace = C.SDL_COLORSPACE_SRGB
	SDL_COLORSPACE_JPEG           SDL_Colorspace = C.SDL_COLORSPACE_JPEG
	SDL_COLORSPACE_BT601_LIMITED  SDL_Colorspace = C.SDL_COLORSPACE_BT601_LIMITED
	SDL_COLORSPACE_BT601_FULL     SDL_Colorspace = C.SDL_COLORSPACE_BT601_FULL
	SDL_COLORSPACE_BT709_LIMITED  SDL_Colorspace = C.SDL_COLORSPACE_BT709_LIMITED
	SDL_COLORSPACE_BT709_FULL     SDL_Colorspace = C.SDL_COLORSPACE_BT709_FULL
	SDL_COLORSPACE_BT2020_LIMITED SDL_Colorspace = C.SDL_COLORSPACE_BT2020_LIMITED
	SDL_COLORSPACE_BT2020_FULL    SDL_Colorspace = C.SDL_COLORSPACE_BT2020_FULL
)

const (
	SDL_COLOR_TYPE_RGB   SDL_ColorType = C.SDL_COLOR_TYPE_RGB
	SDL_COLOR_TYPE_YCBCR SDL_ColorType = C.SDL_COLOR_TYPE_YCBCR

	SDL_COLOR_RANGE_LIMITED SDL_ColorRange = C.SDL_COLOR_RANGE_LIMITED
	SDL_COLOR_RANGE_FULL    SDL_ColorRange = C.SDL_COLOR_RANGE_FULL

	// These have the values of FFmpeg's, as both are H.273's
	SDL_COLOR_PRIMARIES_BT709          SDL_ColorPrimaries          = C.SDL_COLOR_PRIMARIES_BT709
	SDL_COLOR_PRIMARIES_BT601          SDL_ColorPrimaries          = C.SDL_COLOR_PRIMARIES_BT601
	SDL_COLOR_PRIMARIES_BT2020         SDL_ColorPrimaries          = C.SDL_COLOR_PRIMARIES_BT2020
	SDL_TRANSFER_CHARACTERISTICS_BT709 SDL_TransferCharacteristics = C.SDL_TRANSFER_CHARACTERISTICS_BT709
	SDL_TRANSFER_CHARACTERISTICS_SRGB  SDL_TransferCharacteristics = C.SDL_TRANSFER_CHARACTERISTICS_SRGB
	SDL_TRANSFER_CHARACTERISTICS_PQ    SDL_TransferCharacteristics = C.SDL_TRANSFER_CHARACTERISTICS_PQ
	SDL_TRANSFER_CHARACTERISTICS_HLG   SDL_TransferCharacteristics = C.SDL_TRANSFER_CHARACTERISTICS_HLG
	SDL_MATRIX_COEFFICIENTS_BT709      SDL_MatrixCoefficients      = C.SDL_MATRIX_COEFFICIENTS_BT709
	SDL_MATRIX_COEFFICIENTS_BT601      SDL_MatrixCoefficients      = C.SDL_MATRIX_COEFFICIENTS_BT601
	SDL_MATRIX_COEFFICIENTS_BT2020_NCL SDL_MatrixCoefficients      = C.SDL_MATRIX_COEFFICIENTS_BT2020_NCL

	SDL_CHROMA_LOCATION_NONE    SDL_ChromaLocation = C.SDL_CHROMA_LOCATION_NONE // For RGB
	SDL_CHROMA_LOCATION_LEFT    SDL_ChromaLocation = C.SDL_CHROMA_LOCATION_LEFT
	SDL_CHROMA_LOCATION_CENTER  SDL_ChromaLocation = C.SDL_CHROMA_LOCATION_CENTER
	SDL_CHROMA_LOCATION_TOPLEFT SDL_ChromaLocation = C.SDL_CHROMA_LOCATION_TOPLEFT
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// SDL_GetPixelFormatName returns the name of a pixel format
func SDL_GetPixelFormatName(format SDL_PixelFormat) string {
	return C.GoString(C.SDL_GetPixelFormatName(C.SDL_PixelFormat(format)))
}

// SDL_DEFINE_COLORSPACE returns the color space with some properties
func SDL_DEFINE_COLORSPACE(kind SDL_ColorType, levels SDL_ColorRange, primaries SDL_ColorPrimaries, transfer SDL_TransferCharacteristics, matrix SDL_MatrixCoefficients, chroma SDL_ChromaLocation) SDL_Colorspace {
	return SDL_Colorspace(C.go_colorspace(C.int(kind), C.int(levels), C.int(primaries), C.int(transfer), C.int(matrix), C.int(chroma)))
}
