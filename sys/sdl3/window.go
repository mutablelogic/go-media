package sdl

import (
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#include <SDL3/SDL.h>
#include <stdlib.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	SDL_Window      C.SDL_Window
	SDL_WindowID    C.SDL_WindowID
	SDL_WindowFlags C.SDL_WindowFlags
	SDL_DisplayID   C.SDL_DisplayID
)

// SDL_Rect is a rectangle, in pixels or a window's units
type SDL_Rect struct {
	X, Y, W, H int
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	SDL_WINDOW_FULLSCREEN         SDL_WindowFlags = C.SDL_WINDOW_FULLSCREEN
	SDL_WINDOW_HIDDEN             SDL_WindowFlags = C.SDL_WINDOW_HIDDEN
	SDL_WINDOW_BORDERLESS         SDL_WindowFlags = C.SDL_WINDOW_BORDERLESS
	SDL_WINDOW_RESIZABLE          SDL_WindowFlags = C.SDL_WINDOW_RESIZABLE
	SDL_WINDOW_MINIMIZED          SDL_WindowFlags = C.SDL_WINDOW_MINIMIZED
	SDL_WINDOW_MAXIMIZED          SDL_WindowFlags = C.SDL_WINDOW_MAXIMIZED
	SDL_WINDOW_OCCLUDED           SDL_WindowFlags = C.SDL_WINDOW_OCCLUDED
	SDL_WINDOW_HIGH_PIXEL_DENSITY SDL_WindowFlags = C.SDL_WINDOW_HIGH_PIXEL_DENSITY // Has every pixel of the display
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// SDL_GetCurrentVideoDriver returns the name of the video driver, such as "cocoa", or
// empty when video isn't started
func SDL_GetCurrentVideoDriver() string {
	return C.GoString(C.SDL_GetCurrentVideoDriver())
}

// SDL_CreateWindow makes a window. Its size isn't in pixels when the display's density
// is high: see SDL_GetWindowSizeInPixels.
func SDL_CreateWindow(title string, width, height int, flags SDL_WindowFlags) (*SDL_Window, error) {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	var window *C.SDL_Window
	if err := try(func() bool {
		window = C.SDL_CreateWindow(cTitle, C.int(width), C.int(height), C.SDL_WindowFlags(flags))
		return window != nil
	}); err != nil {
		return nil, err
	}
	return (*SDL_Window)(window), nil
}

// SDL_DestroyWindow closes a window, and destroys its renderer
func SDL_DestroyWindow(window *SDL_Window) {
	C.SDL_DestroyWindow((*C.SDL_Window)(window))
}

// SDL_GetWindowID returns the id of a window, which its events have
func SDL_GetWindowID(window *SDL_Window) SDL_WindowID {
	return SDL_WindowID(C.SDL_GetWindowID((*C.SDL_Window)(window)))
}

// SDL_GetWindowFlags returns what a window is, such as whether it's full screen
func SDL_GetWindowFlags(window *SDL_Window) SDL_WindowFlags {
	return SDL_WindowFlags(C.SDL_GetWindowFlags((*C.SDL_Window)(window)))
}

func SDL_SetWindowTitle(window *SDL_Window, title string) error {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	return try(func() bool { return bool(C.SDL_SetWindowTitle((*C.SDL_Window)(window), cTitle)) })
}

func SDL_GetWindowTitle(window *SDL_Window) string {
	return C.GoString(C.SDL_GetWindowTitle((*C.SDL_Window)(window)))
}

func SDL_SetWindowSize(window *SDL_Window, width, height int) error {
	return try(func() bool {
		return bool(C.SDL_SetWindowSize((*C.SDL_Window)(window), C.int(width), C.int(height)))
	})
}

func SDL_GetWindowSize(window *SDL_Window) (width, height int, err error) {
	var w, h C.int
	err = try(func() bool { return bool(C.SDL_GetWindowSize((*C.SDL_Window)(window), &w, &h)) })
	return int(w), int(h), err
}

func SDL_GetWindowSizeInPixels(window *SDL_Window) (width, height int, err error) {
	var w, h C.int
	err = try(func() bool { return bool(C.SDL_GetWindowSizeInPixels((*C.SDL_Window)(window), &w, &h)) })
	return int(w), int(h), err
}

// SDL_SetWindowAspectRatio limits a window's width over its height, or zero for no limit
func SDL_SetWindowAspectRatio(window *SDL_Window, least, most float32) error {
	return try(func() bool {
		return bool(C.SDL_SetWindowAspectRatio((*C.SDL_Window)(window), C.float(least), C.float(most)))
	})
}

// SDL_SetWindowFullscreen makes a window full screen, or not, which may be done later:
// SDL_SyncWindow waits for it
func SDL_SetWindowFullscreen(window *SDL_Window, fullscreen bool) error {
	return try(func() bool {
		return bool(C.SDL_SetWindowFullscreen((*C.SDL_Window)(window), C.bool(fullscreen)))
	})
}

// SDL_SyncWindow waits until changes to a window are done, and returns an error when
// that takes too long
func SDL_SyncWindow(window *SDL_Window) error {
	return try(func() bool { return bool(C.SDL_SyncWindow((*C.SDL_Window)(window))) })
}

func SDL_ShowWindow(window *SDL_Window) error {
	return try(func() bool { return bool(C.SDL_ShowWindow((*C.SDL_Window)(window))) })
}

func SDL_HideWindow(window *SDL_Window) error {
	return try(func() bool { return bool(C.SDL_HideWindow((*C.SDL_Window)(window))) })
}

// SDL_GetWindowPixelDensity returns how many pixels there are in each of a window's
// units, or zero when it fails
func SDL_GetWindowPixelDensity(window *SDL_Window) float32 {
	return float32(C.SDL_GetWindowPixelDensity((*C.SDL_Window)(window)))
}

func SDL_GetPrimaryDisplay() (SDL_DisplayID, error) {
	var id C.SDL_DisplayID
	err := try(func() bool {
		id = C.SDL_GetPrimaryDisplay()
		return id != 0
	})
	return SDL_DisplayID(id), err
}

func SDL_GetDisplayForWindow(window *SDL_Window) (SDL_DisplayID, error) {
	var id C.SDL_DisplayID
	err := try(func() bool {
		id = C.SDL_GetDisplayForWindow((*C.SDL_Window)(window))
		return id != 0
	})
	return SDL_DisplayID(id), err
}

// SDL_GetDisplayUsableBounds returns the part of a display which a window can have,
// without menus and docks, in a window's units
func SDL_GetDisplayUsableBounds(display SDL_DisplayID) (SDL_Rect, error) {
	var rect C.SDL_Rect
	err := try(func() bool { return bool(C.SDL_GetDisplayUsableBounds(C.SDL_DisplayID(display), &rect)) })
	return SDL_Rect{int(rect.x), int(rect.y), int(rect.w), int(rect.h)}, err
}

// SDL_DisableScreenSaver stops the display from sleeping, which it doesn't by default
func SDL_DisableScreenSaver() error {
	return try(func() bool { return bool(C.SDL_DisableScreenSaver()) })
}

func SDL_EnableScreenSaver() error {
	return try(func() bool { return bool(C.SDL_EnableScreenSaver()) })
}

// SDL_ShowCursor shows the mouse's cursor over the program's windows
func SDL_ShowCursor() error {
	return try(func() bool { return bool(C.SDL_ShowCursor()) })
}

// SDL_HideCursor hides the mouse's cursor over the program's windows
func SDL_HideCursor() error {
	return try(func() bool { return bool(C.SDL_HideCursor()) })
}
