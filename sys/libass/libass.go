package libass

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libass
#include <ass/ass.h>
#include <stdlib.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	// ASS_Library has the fonts
	ASS_Library C.ASS_Library

	// ASS_Renderer draws at a size
	ASS_Renderer C.ASS_Renderer

	// ASS_Track has subtitles, and their styles
	ASS_Track C.ASS_Track

	// ASS_Image is a shape which is drawn in one color, and is one of a list. It's the
	// renderer's, until the next Ass_render_frame.
	ASS_Image C.ASS_Image

	// ASS_DefaultFontProvider is where the system's fonts are from
	ASS_DefaultFontProvider int

	// ASS_Feature is something a track can do which isn't as other programs draw ASS
	ASS_Feature int
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	ASS_FONTPROVIDER_NONE        ASS_DefaultFontProvider = C.ASS_FONTPROVIDER_NONE // Only those which are added
	ASS_FONTPROVIDER_AUTODETECT  ASS_DefaultFontProvider = C.ASS_FONTPROVIDER_AUTODETECT
	ASS_FONTPROVIDER_CORETEXT    ASS_DefaultFontProvider = C.ASS_FONTPROVIDER_CORETEXT
	ASS_FONTPROVIDER_FONTCONFIG  ASS_DefaultFontProvider = C.ASS_FONTPROVIDER_FONTCONFIG
	ASS_FONTPROVIDER_DIRECTWRITE ASS_DefaultFontProvider = C.ASS_FONTPROVIDER_DIRECTWRITE
)

const (
	ASS_FEATURE_INCOMPATIBLE_EXTENSIONS ASS_Feature = C.ASS_FEATURE_INCOMPATIBLE_EXTENSIONS // All of them, for subtitles which weren't ASS
	ASS_FEATURE_BIDI_BRACKETS           ASS_Feature = C.ASS_FEATURE_BIDI_BRACKETS
	ASS_FEATURE_WHOLE_TEXT_LAYOUT       ASS_Feature = C.ASS_FEATURE_WHOLE_TEXT_LAYOUT
	ASS_FEATURE_WRAP_UNICODE            ASS_Feature = C.ASS_FEATURE_WRAP_UNICODE // Lines break as Unicode says, such as for Chinese. It needs libunibreak
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - LIBRARY

// Ass_library_version returns the version of the library which is linked
func Ass_library_version() (major, minor, micro int) {
	// Each digit is decimal, such as 0x01705000 for 0.17.5
	v := int(C.ass_library_version())
	return v >> 28, (v>>24&0xF)*10 + v>>20&0xF, (v>>16&0xF)*10 + v>>12&0xF
}

// Ass_library_init returns a library, or nil when there's no memory. Its messages aren't
// printed: see Ass_set_message_cb. It's freed with Ass_library_done.
func Ass_library_init() *ASS_Library {
	library := (*ASS_Library)(C.ass_library_init())
	if library != nil {
		Ass_set_message_cb(library, nil)
	}
	return library
}

// Ass_library_done frees a library, after its renderers and tracks
func Ass_library_done(library *ASS_Library) {
	// Before it's freed, as another may then have the same address
	Ass_set_message_cb(library, nil)
	C.ass_library_done((*C.ASS_Library)(library))
}

// Ass_add_font adds a font, such as one which is attached to a Matroska file. Renderers use
// it from their next Ass_set_fonts.
func Ass_add_font(library *ASS_Library, name string, data []byte) {
	if len(data) == 0 {
		return
	}
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	C.ass_add_font((*C.ASS_Library)(library), cName, (*C.char)(unsafe.Pointer(&data[0])), C.int(len(data)))
}

// Ass_clear_fonts removes the fonts which were added. No renderer may use them, so there
// are none, or each is given fonts again with Ass_set_fonts before it draws.
func Ass_clear_fonts(library *ASS_Library) {
	C.ass_clear_fonts((*C.ASS_Library)(library))
}

// Ass_set_fonts_dir sets a folder whose fonts are used too, or none when it's empty
func Ass_set_fonts_dir(library *ASS_Library, dir string) {
	cDir := cString(dir)
	defer C.free(unsafe.Pointer(cDir))
	C.ass_set_fonts_dir((*C.ASS_Library)(library), cDir)
}

// Ass_set_extract_fonts sets whether the fonts in ASS files are used
func Ass_set_extract_fonts(library *ASS_Library, extract bool) {
	C.ass_set_extract_fonts((*C.ASS_Library)(library), cBool(extract))
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - RENDERER

// Ass_renderer_init returns a renderer, or nil when it can't be made. It draws once it has a
// size and fonts, and is freed with Ass_renderer_done.
func Ass_renderer_init(library *ASS_Library) *ASS_Renderer {
	return (*ASS_Renderer)(C.ass_renderer_init((*C.ASS_Library)(library)))
}

// Ass_renderer_done frees a renderer, and its images
func Ass_renderer_done(renderer *ASS_Renderer) {
	C.ass_renderer_done((*C.ASS_Renderer)(renderer))
}

// Ass_set_frame_size sets the size which is drawn, including any margins
func Ass_set_frame_size(renderer *ASS_Renderer, width, height int) {
	C.ass_set_frame_size((*C.ASS_Renderer)(renderer), C.int(width), C.int(height))
}

// Ass_set_storage_size sets the size of the video as it's stored, which some effects are
// in proportion to, or zeros when it isn't known
func Ass_set_storage_size(renderer *ASS_Renderer, width, height int) {
	C.ass_set_storage_size((*C.ASS_Renderer)(renderer), C.int(width), C.int(height))
}

// Ass_set_margins sets how much of the frame is outside of the video, such as black bars.
// They're negative when the video is larger than the frame.
func Ass_set_margins(renderer *ASS_Renderer, top, bottom, left, right int) {
	C.ass_set_margins((*C.ASS_Renderer)(renderer), C.int(top), C.int(bottom), C.int(left), C.int(right))
}

// Ass_set_use_margins sets whether subtitles without a position are drawn in the margins.
// One which has been drawn stays where it is until the size or margins change, so set it before
// them.
func Ass_set_use_margins(renderer *ASS_Renderer, use bool) {
	C.ass_set_use_margins((*C.ASS_Renderer)(renderer), cBool(use))
}

// Ass_set_pixel_aspect sets the shape of the frame's pixels, which is one when they're
// square, or zero for it to be from the sizes
func Ass_set_pixel_aspect(renderer *ASS_Renderer, aspect float64) {
	C.ass_set_pixel_aspect((*C.ASS_Renderer)(renderer), C.double(aspect))
}

// Ass_set_font_scale makes the text larger or smaller, where one is its own size
func Ass_set_font_scale(renderer *ASS_Renderer, scale float64) {
	C.ass_set_font_scale((*C.ASS_Renderer)(renderer), C.double(scale))
}

// Ass_set_fonts finds the fonts, which can take some time. The file of a font and the name
// of a family are used for what others don't have, and are empty for none. The config is a
// file for fontconfig, or empty for the system's.
func Ass_set_fonts(renderer *ASS_Renderer, font, family string, provider ASS_DefaultFontProvider, config string) {
	cFont, cFamily, cConfig := cString(font), cString(family), cString(config)
	defer C.free(unsafe.Pointer(cFont))
	defer C.free(unsafe.Pointer(cFamily))
	defer C.free(unsafe.Pointer(cConfig))
	C.ass_set_fonts((*C.ASS_Renderer)(renderer), cFont, cFamily, C.int(provider), cConfig, 1)
}

// Ass_render_frame draws the subtitles at a time, and returns the first image, or nil when
// there are none. The change since the last one is 0 when it's the same, 1 when the images
// only moved, and otherwise 2.
func Ass_render_frame(renderer *ASS_Renderer, track *ASS_Track, at time.Duration) (image *ASS_Image, change int) {
	var cChange C.int
	image = (*ASS_Image)(C.ass_render_frame((*C.ASS_Renderer)(renderer), (*C.ASS_Track)(track), C.longlong(at.Milliseconds()), &cChange))
	return image, int(cChange)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - TRACK

// Ass_new_track returns a track without subtitles, or nil when there's no memory. It's freed
// with Ass_free_track.
func Ass_new_track(library *ASS_Library) *ASS_Track {
	return (*ASS_Track)(C.ass_new_track((*C.ASS_Library)(library)))
}

// Ass_read_memory returns a track with an ASS file's subtitles, in UTF-8. It's freed with
// Ass_free_track.
func Ass_read_memory(library *ASS_Library, data []byte) (*ASS_Track, error) {
	if len(data) > 0 {
		cData := C.CBytes(data)
		defer C.free(cData)
		if track := C.ass_read_memory((*C.ASS_Library)(library), (*C.char)(cData), C.size_t(len(data)), nil); track != nil {
			return (*ASS_Track)(track), nil
		}
	}
	return nil, errors.New("libass: it isn't an ASS file")
}

// Ass_free_track frees a track
func Ass_free_track(track *ASS_Track) {
	C.ass_free_track((*C.ASS_Track)(track))
}

// Ass_process_codec_private adds the start of an ASS file, which has the styles, and which
// for a decoder of FFmpeg's is its subtitle header
func Ass_process_codec_private(track *ASS_Track, header []byte) {
	if len(header) > 0 {
		C.ass_process_codec_private((*C.ASS_Track)(track), (*C.char)(unsafe.Pointer(&header[0])), C.int(len(header)))
	}
}

// Ass_process_chunk adds a subtitle, as Matroska has them and FFmpeg decodes them, such as
// "0,0,Default,,0,0,0,,Hello". The first field is its number, and one which was added already
// is left out: see Ass_set_check_readorder.
func Ass_process_chunk(track *ASS_Track, line string, start, duration time.Duration) {
	if line == "" {
		return
	}
	cLine := C.CString(line)
	defer C.free(unsafe.Pointer(cLine))
	C.ass_process_chunk((*C.ASS_Track)(track), cLine, C.int(len(line)), C.longlong(start.Milliseconds()), C.longlong(duration.Milliseconds()))
}

// Ass_set_check_readorder sets whether a subtitle with the number of another is left out,
// which it is at first
func Ass_set_check_readorder(track *ASS_Track, check bool) {
	C.ass_set_check_readorder((*C.ASS_Track)(track), cBool(check))
}

// Ass_flush_events removes the subtitles, such as for a seek, but not the styles
func Ass_flush_events(track *ASS_Track) {
	C.ass_flush_events((*C.ASS_Track)(track))
}

// Ass_track_set_feature sets whether a track has a feature. It's an error when libass was
// built without it.
func Ass_track_set_feature(track *ASS_Track, feature ASS_Feature, enable bool) error {
	if C.ass_track_set_feature((*C.ASS_Track)(track), C.ASS_Feature(feature), cBool(enable)) != 0 {
		return fmt.Errorf("libass: feature %d isn't available", feature)
	}
	return nil
}

// Events returns how many subtitles there are
func (t *ASS_Track) Events() int {
	return int(t.n_events)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - IMAGE

// Next returns the image which is drawn over this one, or nil
func (i *ASS_Image) Next() *ASS_Image {
	return (*ASS_Image)(i.next)
}

// Size returns the size, which can be zero
func (i *ASS_Image) Size() (width, height int) {
	return int(i.w), int(i.h)
}

// Dst returns where it's drawn in the frame
func (i *ASS_Image) Dst() (x, y int) {
	return int(i.dst_x), int(i.dst_y)
}

// Color returns its color, and how opaque that is, where 255 is opaque
func (i *ASS_Image) Color() (r, g, b, a uint8) {
	c := uint32(i.color)
	return uint8(c >> 24), uint8(c >> 16), uint8(c >> 8), 255 - uint8(c)
}

// Bitmap returns how much of each pixel the shape covers, up to 255, and how many bytes
// there are from one row to the next. The last row ends with its width. It isn't a copy.
func (i *ASS_Image) Bitmap() (data []byte, stride int) {
	if i.w <= 0 || i.h <= 0 {
		return nil, int(i.stride)
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(i.bitmap)), int(i.stride)*(int(i.h)-1)+int(i.w)), int(i.stride)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// cString returns a string to free, or nil when it's empty
func cString(v string) *C.char {
	if v == "" {
		return nil
	}
	return C.CString(v)
}

func cBool(v bool) C.int {
	if v {
		return 1
	}
	return 0
}
