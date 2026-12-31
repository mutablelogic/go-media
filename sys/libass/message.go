package libass

import (
	"runtime/cgo"
	"strings"
	"sync"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#include <ass/ass.h>
#include <stdint.h>
#include <stdio.h>

extern void goLibassMessage(uintptr_t handle, int level, char* message);

static void libass_message(int level, const char* fmt, va_list args, void* data) {
	char message[1024];
	if (data != NULL && vsnprintf(message, sizeof(message), fmt, args) >= 0) {
		goLibassMessage((uintptr_t)data, level, message);
	}
}

static void libass_set_message(ASS_Library* library, uintptr_t handle) {
	ass_set_message_cb(library, libass_message, (void*)handle);
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// MessageFunc is given what libass logs. The level is 0 when it can't go on, 1 for an error,
// 2 for a warning, 4 for information, and more for what's only for finding a fault.
type MessageFunc func(level int, message string)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// The function of each library
var (
	messagesMu sync.Mutex
	messages   = map[*ASS_Library]cgo.Handle{}
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Ass_set_message_cb sets what's given a library's messages, which are dropped when it's nil
func Ass_set_message_cb(library *ASS_Library, fn MessageFunc) {
	var handle cgo.Handle
	if fn != nil {
		handle = cgo.NewHandle(fn)
	}
	C.libass_set_message((*C.ASS_Library)(library), C.uintptr_t(handle))
	releaseMessages(library)
	if fn != nil {
		messagesMu.Lock()
		defer messagesMu.Unlock()
		messages[library] = handle
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// releaseMessages forgets a library's function
func releaseMessages(library *ASS_Library) {
	messagesMu.Lock()
	defer messagesMu.Unlock()
	if handle, exists := messages[library]; exists {
		handle.Delete()
		delete(messages, library)
	}
}

//export goLibassMessage
func goLibassMessage(handle C.uintptr_t, level C.int, message *C.char) {
	cgo.Handle(handle).Value().(MessageFunc)(int(level), strings.TrimSpace(C.GoString(message)))
}
