/*
The low-level bindings for SDL3, of what's needed to play audio and video: windows,
textures, audio streams and events. They follow SDL's own API closely.

Windows, renderers, textures and events are only for the main thread, which is the one
SDL_Init is called from. On macOS it has to be the program's first thread, so lock it
in an init function, and call SDL from main:

	func init() {
		runtime.LockOSThread()
	}

Audio streams, SDL_PushEvent and SDL_GetTicks can be used from any goroutine.

Ref: https://wiki.libsdl.org/SDL3/FrontPage
*/
package sdl
