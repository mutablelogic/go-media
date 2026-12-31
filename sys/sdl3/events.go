package sdl

import (
	"errors"
	"time"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#include <SDL3/SDL.h>

static bool go_push_user_event(Uint32 type, Sint32 code) {
	SDL_Event event;
	SDL_zero(event);
	event.type = type;
	event.user.code = code;
	return SDL_PushEvent(&event);
}

// Go has a union as bytes, so its fields are from here
static Uint32 go_event_type(const SDL_Event *e) { return e->type; }
static SDL_WindowID go_event_window(const SDL_Event *e) {
	// From the event, as its window may have been destroyed since
	if (e->type >= SDL_EVENT_WINDOW_FIRST && e->type <= SDL_EVENT_WINDOW_LAST) {
		return e->window.windowID;
	}
	switch (e->type) {
	case SDL_EVENT_KEY_DOWN:
	case SDL_EVENT_KEY_UP:
		return e->key.windowID;
	case SDL_EVENT_MOUSE_MOTION:
		return e->motion.windowID;
	case SDL_EVENT_MOUSE_BUTTON_DOWN:
	case SDL_EVENT_MOUSE_BUTTON_UP:
		return e->button.windowID;
	case SDL_EVENT_MOUSE_WHEEL:
		return e->wheel.windowID;
	}
	SDL_Window *window = SDL_GetWindowFromEvent(e);
	return window ? SDL_GetWindowID(window) : 0;
}
static SDL_KeyboardEvent go_event_key(const SDL_Event *e) { return e->key; }
static SDL_MouseButtonEvent go_event_button(const SDL_Event *e) { return e->button; }
static SDL_MouseMotionEvent go_event_motion(const SDL_Event *e) { return e->motion; }
static SDL_MouseWheelEvent go_event_wheel(const SDL_Event *e) { return e->wheel; }
static Sint32 go_event_code(const SDL_Event *e) { return e->user.code; }
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	SDL_Event     C.SDL_Event
	SDL_EventType C.SDL_EventType
	SDL_Keycode   C.SDL_Keycode
	SDL_Keymod    C.SDL_Keymod
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	SDL_EVENT_QUIT                      SDL_EventType = C.SDL_EVENT_QUIT // Such as when the last window is closed
	SDL_EVENT_WINDOW_SHOWN              SDL_EventType = C.SDL_EVENT_WINDOW_SHOWN
	SDL_EVENT_WINDOW_HIDDEN             SDL_EventType = C.SDL_EVENT_WINDOW_HIDDEN
	SDL_EVENT_WINDOW_EXPOSED            SDL_EventType = C.SDL_EVENT_WINDOW_EXPOSED // It has to be drawn again
	SDL_EVENT_WINDOW_RESIZED            SDL_EventType = C.SDL_EVENT_WINDOW_RESIZED
	SDL_EVENT_WINDOW_PIXEL_SIZE_CHANGED SDL_EventType = C.SDL_EVENT_WINDOW_PIXEL_SIZE_CHANGED
	SDL_EVENT_WINDOW_MINIMIZED          SDL_EventType = C.SDL_EVENT_WINDOW_MINIMIZED
	SDL_EVENT_WINDOW_RESTORED           SDL_EventType = C.SDL_EVENT_WINDOW_RESTORED
	SDL_EVENT_WINDOW_CLOSE_REQUESTED    SDL_EventType = C.SDL_EVENT_WINDOW_CLOSE_REQUESTED
	SDL_EVENT_WINDOW_ENTER_FULLSCREEN   SDL_EventType = C.SDL_EVENT_WINDOW_ENTER_FULLSCREEN
	SDL_EVENT_WINDOW_LEAVE_FULLSCREEN   SDL_EventType = C.SDL_EVENT_WINDOW_LEAVE_FULLSCREEN
	SDL_EVENT_KEY_DOWN                  SDL_EventType = C.SDL_EVENT_KEY_DOWN
	SDL_EVENT_KEY_UP                    SDL_EventType = C.SDL_EVENT_KEY_UP
	SDL_EVENT_MOUSE_MOTION              SDL_EventType = C.SDL_EVENT_MOUSE_MOTION
	SDL_EVENT_MOUSE_BUTTON_DOWN         SDL_EventType = C.SDL_EVENT_MOUSE_BUTTON_DOWN
	SDL_EVENT_MOUSE_BUTTON_UP           SDL_EventType = C.SDL_EVENT_MOUSE_BUTTON_UP
	SDL_EVENT_MOUSE_WHEEL               SDL_EventType = C.SDL_EVENT_MOUSE_WHEEL
	SDL_EVENT_USER                      SDL_EventType = C.SDL_EVENT_USER // The first which SDL_RegisterEvents returns
)

// A key which is a character has its code, in lower case, such as SDL_Keycode('f')
const (
	SDLK_RETURN SDL_Keycode = C.SDLK_RETURN
	SDLK_ESCAPE SDL_Keycode = C.SDLK_ESCAPE
	SDLK_SPACE  SDL_Keycode = C.SDLK_SPACE
	SDLK_LEFT   SDL_Keycode = C.SDLK_LEFT
	SDLK_RIGHT  SDL_Keycode = C.SDLK_RIGHT
	SDLK_UP     SDL_Keycode = C.SDLK_UP
	SDLK_DOWN   SDL_Keycode = C.SDLK_DOWN
	SDLK_HOME   SDL_Keycode = C.SDLK_HOME
	SDLK_END    SDL_Keycode = C.SDLK_END

	SDL_KMOD_SHIFT SDL_Keymod = C.SDL_KMOD_SHIFT
	SDL_KMOD_CTRL  SDL_Keymod = C.SDL_KMOD_CTRL
	SDL_KMOD_ALT   SDL_Keymod = C.SDL_KMOD_ALT
	SDL_KMOD_GUI   SDL_Keymod = C.SDL_KMOD_GUI // Command on a Mac
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// SDL_PollEvent returns the next event, or false when there are none
func SDL_PollEvent() (*SDL_Event, bool) {
	var event C.SDL_Event
	if !bool(C.SDL_PollEvent(&event)) {
		return nil, false
	}
	return (*SDL_Event)(&event), true
}

// SDL_WaitEventTimeout waits for the next event, and returns false when there are none
// in that time, to the millisecond above, and up to twelve days
func SDL_WaitEventTimeout(timeout time.Duration) (*SDL_Event, bool) {
	timeout = min(max(0, timeout), (1<<30)*time.Millisecond)
	ms := (timeout + time.Millisecond - 1) / time.Millisecond
	var event C.SDL_Event
	if !bool(C.SDL_WaitEventTimeout(&event, C.Sint32(ms))) {
		return nil, false
	}
	return (*SDL_Event)(&event), true
}

// SDL_RegisterEvents returns the first of a number of types for a program's own events
func SDL_RegisterEvents(n int) (SDL_EventType, error) {
	t := C.SDL_RegisterEvents(C.int(n))
	if t == 0 {
		return 0, errors.New("there aren't enough event types")
	}
	return SDL_EventType(t), nil
}

// SDL_PushEvent adds an event of a program's own type, which any goroutine can, such as
// to wake SDL_WaitEventTimeout
func SDL_PushEvent(t SDL_EventType, code int32) error {
	if t < SDL_EVENT_USER {
		return errors.New("the type isn't from SDL_RegisterEvents")
	}
	return try(func() bool { return bool(C.go_push_user_event(C.Uint32(t), C.Sint32(code))) })
}

// Type returns what an event is
func (e *SDL_Event) Type() SDL_EventType {
	return SDL_EventType(C.go_event_type(e.c()))
}

// WindowID returns the id of the window which an event is for, or zero
func (e *SDL_Event) WindowID() SDL_WindowID {
	return SDL_WindowID(C.go_event_window(e.c()))
}

// Key returns the key of a keyboard event, what was held with it, and whether it's
// repeated as it's held down
func (e *SDL_Event) Key() (key SDL_Keycode, mod SDL_Keymod, repeat bool) {
	if t := e.Type(); t != SDL_EVENT_KEY_DOWN && t != SDL_EVENT_KEY_UP {
		return 0, 0, false
	}
	k := C.go_event_key(e.c())
	return SDL_Keycode(k.key), SDL_Keymod(k.mod), bool(k.repeat)
}

// Button returns the button of a mouse event, which is 1 for the left one, and how many
// clicks there were
func (e *SDL_Event) Button() (button, clicks int) {
	if t := e.Type(); t != SDL_EVENT_MOUSE_BUTTON_DOWN && t != SDL_EVENT_MOUSE_BUTTON_UP {
		return 0, 0
	}
	b := C.go_event_button(e.c())
	return int(b.button), int(b.clicks)
}

// Position returns where the mouse was, in the window's units
func (e *SDL_Event) Position() (x, y float32) {
	switch e.Type() {
	case SDL_EVENT_MOUSE_MOTION:
		m := C.go_event_motion(e.c())
		return float32(m.x), float32(m.y)
	case SDL_EVENT_MOUSE_BUTTON_DOWN, SDL_EVENT_MOUSE_BUTTON_UP:
		b := C.go_event_button(e.c())
		return float32(b.x), float32(b.y)
	case SDL_EVENT_MOUSE_WHEEL:
		w := C.go_event_wheel(e.c())
		return float32(w.mouse_x), float32(w.mouse_y)
	}
	return 0, 0
}

// Wheel returns how far a mouse wheel was turned, to the right and away from the user,
// which is also so when the system scrolls the other way
func (e *SDL_Event) Wheel() (x, y float32) {
	if e.Type() != SDL_EVENT_MOUSE_WHEEL {
		return 0, 0
	}
	w := C.go_event_wheel(e.c())
	if w.direction == C.SDL_MOUSEWHEEL_FLIPPED {
		w.x, w.y = -w.x, -w.y
	}
	return float32(w.x), float32(w.y)
}

// Code returns the code given to SDL_PushEvent
func (e *SDL_Event) Code() int32 {
	if e.Type() < SDL_EVENT_USER {
		return 0
	}
	return int32(C.go_event_code(e.c()))
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (e *SDL_Event) c() *C.SDL_Event {
	return (*C.SDL_Event)(unsafe.Pointer(e))
}
