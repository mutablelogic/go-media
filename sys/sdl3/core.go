package sdl

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: sdl3
#include <SDL3/SDL.h>
#include <stdlib.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// SDL_InitFlags are the parts of SDL to start
type (
	SDL_InitFlags C.SDL_InitFlags
	SDL_ThreadID  C.SDL_ThreadID
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	SDL_INIT_AUDIO  SDL_InitFlags = C.SDL_INIT_AUDIO
	SDL_INIT_VIDEO  SDL_InitFlags = C.SDL_INIT_VIDEO // And events
	SDL_INIT_EVENTS SDL_InitFlags = C.SDL_INIT_EVENTS
)

// Hints, which are set before SDL_Init
const (
	SDL_HINT_VIDEO_DRIVER              = C.SDL_HINT_VIDEO_DRIVER              // Such as "dummy", which needs no screen
	SDL_HINT_AUDIO_DRIVER              = C.SDL_HINT_AUDIO_DRIVER              // Such as "dummy", which needs no speakers
	SDL_HINT_RENDER_DRIVER             = C.SDL_HINT_RENDER_DRIVER             // Such as "software"
	SDL_HINT_QUIT_ON_LAST_WINDOW_CLOSE = C.SDL_HINT_QUIT_ON_LAST_WINDOW_CLOSE // "0" leaves out SDL_EVENT_QUIT when the last window is asked to close
	SDL_HINT_NO_SIGNAL_HANDLERS        = C.SDL_HINT_NO_SIGNAL_HANDLERS        // "1" leaves an interrupt to the program, which otherwise is SDL_EVENT_QUIT
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// SDL_Init starts parts of SDL. The thread it's called from is SDL's main thread.
func SDL_Init(flags SDL_InitFlags) error {
	return try(func() bool { return bool(C.SDL_Init(C.SDL_InitFlags(flags))) })
}

// SDL_WasInit returns which parts of SDL are started
func SDL_WasInit(flags SDL_InitFlags) SDL_InitFlags {
	return SDL_InitFlags(C.SDL_WasInit(C.SDL_InitFlags(flags)))
}

// SDL_Quit stops SDL, after everything which was made with it is destroyed
func SDL_Quit() {
	C.SDL_Quit()
}

// SDL_IsMainThread returns whether it's called from SDL's main thread
func SDL_IsMainThread() bool {
	return bool(C.SDL_IsMainThread())
}

// SDL_GetCurrentThreadID returns the id of the thread which it's called on, which can be
// before SDL_Init. A goroutine moves between threads, unless it's locked to one.
func SDL_GetCurrentThreadID() SDL_ThreadID {
	return SDL_ThreadID(C.SDL_GetCurrentThreadID())
}

// SDL_SetHint sets a hint, which an environment variable with its name comes before
func SDL_SetHint(name, value string) error {
	cName, cValue := C.CString(name), C.CString(value)
	defer C.free(unsafe.Pointer(cName))
	defer C.free(unsafe.Pointer(cValue))
	return try(func() bool { return bool(C.SDL_SetHint(cName, cValue)) })
}

// SDL_GetHint returns a hint, or "" when it isn't set
func SDL_GetHint(name string) string {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	return C.GoString(C.SDL_GetHint(cName))
}

// SDL_GetVersion returns the version of the library which is linked
func SDL_GetVersion() (major, minor, micro int) {
	v := int(C.SDL_GetVersion())
	return v / 1000000, v / 1000 % 1000, v % 1000
}

// SDL_GetTicks returns how long it is since SDL started
func SDL_GetTicks() time.Duration {
	return time.Duration(C.SDL_GetTicksNS())
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// try calls a function which returns false when it fails, and returns SDL's error. SDL
// has one for each thread, so the goroutine stays on its own until it's read.
func try(fn func() bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if fn() {
		return nil
	}
	if text := C.GoString(C.SDL_GetError()); text != "" {
		return errors.New(text)
	}
	return errors.New("SDL failed, without saying why")
}

// checkRows returns an error when data is smaller than the rows which SDL would read
// from it
func checkRows(name string, data []byte, pitch, width, rows int) error {
	if width <= 0 || rows <= 0 {
		return fmt.Errorf("%s: the size isn't valid", name)
	} else if pitch < width {
		return fmt.Errorf("%s: the pitch is %d, which is less than a row of %d bytes", name, pitch, width)
	} else if need := pitch*(rows-1) + width; len(data) < need {
		return fmt.Errorf("%s: %d bytes are less than the %d which are needed", name, len(data), need)
	}
	return nil
}
