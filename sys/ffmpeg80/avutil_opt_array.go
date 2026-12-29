package ffmpeg

import (
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <stdlib.h>
#include <libavutil/opt.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// FUNCTIONS - av_opt_set_array

// AVUtil_opt_get_array_size returns the number of elements in an array option.
func AVUtil_opt_get_array_size(obj unsafe.Pointer, name string, search_flags int) (uint, error) {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))

	var size C.uint
	if ret := C.av_opt_get_array_size(obj, cName, C.int(search_flags), &size); ret < 0 {
		return 0, AVError(ret)
	}
	return uint(size), nil
}

// AVUtil_opt_set_array_int sets an array option to integer values, replacing
// those it has. With no values, the array is emptied.
func AVUtil_opt_set_array_int(obj unsafe.Pointer, name string, values []int, search_flags int) error {
	elems := make([]C.int64_t, len(values))
	for i, value := range values {
		elems[i] = C.int64_t(value)
	}
	return avutil_opt_set_array(obj, name, elems, C.AV_OPT_TYPE_INT64, search_flags)
}

// AVUtil_opt_set_array_pixel_fmt sets an array option to pixel formats,
// replacing those it has. With no formats, the array is emptied.
func AVUtil_opt_set_array_pixel_fmt(obj unsafe.Pointer, name string, fmts []AVPixelFormat, search_flags int) error {
	return avutil_opt_set_array(obj, name, fmts, C.AV_OPT_TYPE_PIXEL_FMT, search_flags)
}

// AVUtil_opt_set_array_sample_fmt sets an array option to sample formats,
// replacing those it has. With no formats, the array is emptied.
func AVUtil_opt_set_array_sample_fmt(obj unsafe.Pointer, name string, fmts []AVSampleFormat, search_flags int) error {
	return avutil_opt_set_array(obj, name, fmts, C.AV_OPT_TYPE_SAMPLE_FMT, search_flags)
}

// AVUtil_opt_set_array_channel_layout sets an array option to channel layouts,
// which are copied, replacing those it has. With no layouts, the array is
// emptied.
func AVUtil_opt_set_array_channel_layout(obj unsafe.Pointer, name string, layouts []AVChannelLayout, search_flags int) error {
	return avutil_opt_set_array(obj, name, layouts, C.AV_OPT_TYPE_CHLAYOUT, search_flags)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// avutil_opt_set_array replaces all of an array option's elements. When
// there's an error in a value, the option isn't changed.
func avutil_opt_set_array[T any](obj unsafe.Pointer, name string, values []T, t C.enum_AVOptionType, search_flags int) error {
	size, err := AVUtil_opt_get_array_size(obj, name, search_flags)
	if err != nil {
		return err
	}

	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))

	// Replace elements from the start, adding those there are more of
	count := uint(len(values))
	if count > 0 {
		if ret := C.av_opt_set_array(obj, cName, C.int(search_flags)|C.AV_OPT_ARRAY_REPLACE, 0, C.uint(count), t, unsafe.Pointer(&values[0])); ret < 0 {
			return AVError(ret)
		}
	}

	// Remove the elements after them
	if size > count {
		if ret := C.av_opt_set_array(obj, cName, C.int(search_flags), C.uint(count), C.uint(size-count), t, nil); ret < 0 {
			return AVError(ret)
		}
	}
	return nil
}
