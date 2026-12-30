package ffmpeg

import (
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavformat
#include <stdatomic.h>
#include <stdlib.h>
#include <libavformat/avformat.h>

typedef struct { atomic_int set; } go_interrupt;

static int go_interrupt_callback(void* opaque) {
	return atomic_load(&((go_interrupt*)opaque)->set);
}

static go_interrupt* go_interrupt_alloc(void) {
	go_interrupt* i = malloc(sizeof(go_interrupt));
	if (i) {
		atomic_init(&i->set, 0);
	}
	return i;
}

static void go_interrupt_store(go_interrupt* i, int set) {
	atomic_store(&i->set, set);
}

static int go_interrupt_load(go_interrupt* i) {
	return atomic_load(&i->set);
}

static void go_interrupt_attach(AVFormatContext* ctx, go_interrupt* i) {
	ctx->interrupt_callback.callback = i ? go_interrupt_callback : NULL;
	ctx->interrupt_callback.opaque = i;
}

// A protocol whose connection was interrupted while it was seeking, such as HTTP,
// doesn't make another when it's at the position it's asked for, so it's moved to
// another and back.
static void go_clear_error(AVFormatContext* ctx) {
	AVIOContext* pb = ctx->pb;
	if (!pb) {
		return;
	}
	pb->error = 0;
	pb->eof_reached = 0;
	if (pb->seek && (pb->seekable & AVIO_SEEKABLE_NORMAL)) {
		int64_t pos = pb->pos;
		pb->seek(pb->opaque, pos > 0 ? pos - 1 : 1, SEEK_SET);
		pb->seek(pb->opaque, pos, SEEK_SET);
	}
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// AVInterrupt stops what FFmpeg is waiting for, such as a network, when it's
// set, which can be from any goroutine. It's a flag in C memory, so FFmpeg
// reads it without calling Go.
type AVInterrupt C.go_interrupt

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Allocate an interrupt which isn't set. Returns nil if it can't be allocated.
func AVFormat_interrupt_alloc() *AVInterrupt {
	return (*AVInterrupt)(C.go_interrupt_alloc())
}

// Free an interrupt, once the contexts which have it are closed.
func AVFormat_interrupt_free(i *AVInterrupt) {
	C.free(unsafe.Pointer(i))
}

// Set or clear the interrupt. While it's set, what waits returns AVERROR_EXIT.
func (i *AVInterrupt) Set(set bool) {
	value := C.int(0)
	if set {
		value = 1
	}
	C.go_interrupt_store((*C.go_interrupt)(i), value)
}

// IsSet returns whether the interrupt is set.
func (i *AVInterrupt) IsSet() bool {
	return C.go_interrupt_load((*C.go_interrupt)(i)) != 0
}

// SetInterrupt sets the interrupt which a context's I/O has, or none when it's
// nil. It's set before the input or output is opened, as each protocol copies it.
func (ctx *AVFormatContext) SetInterrupt(i *AVInterrupt) {
	C.go_interrupt_attach((*C.AVFormatContext)(ctx), (*C.go_interrupt)(i))
}

// ClearError clears the error, or end, of a context's I/O, so that it can be
// read again after it was interrupted.
func (ctx *AVFormatContext) ClearError() {
	C.go_clear_error((*C.AVFormatContext)(ctx))
}
