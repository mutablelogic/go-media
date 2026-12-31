package ffmpeg

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <libavutil/buffer.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// AVBufferRef is a reference to a buffer, which is freed with its last reference
type AVBufferRef C.AVBufferRef

////////////////////////////////////////////////////////////////////////////////
// BINDINGS

// AVUtil_buffer_ref returns another reference to a buffer, or nil if there's no
// memory for it
func AVUtil_buffer_ref(buf *AVBufferRef) *AVBufferRef {
	if buf == nil {
		return nil
	}
	return (*AVBufferRef)(C.av_buffer_ref((*C.AVBufferRef)(buf)))
}

// AVUtil_buffer_unref releases a reference to a buffer, which may be nil
func AVUtil_buffer_unref(buf *AVBufferRef) {
	ref := (*C.AVBufferRef)(buf)
	C.av_buffer_unref(&ref)
}

// AVUtil_buffer_get_ref_count returns the number of references to a buffer
func AVUtil_buffer_get_ref_count(buf *AVBufferRef) int {
	return int(C.av_buffer_get_ref_count((*C.AVBufferRef)(buf)))
}
