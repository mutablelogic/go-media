/*
Package libass provides bindings for libass, which draws subtitles in the ASS format,
which FFmpeg converts other text subtitles to.

A Library has the fonts, a Renderer draws, and a Track has the subtitles:

	library := libass.Ass_library_init()
	defer libass.Ass_library_done(library)
	renderer := libass.Ass_renderer_init(library)
	defer libass.Ass_renderer_done(renderer)
	libass.Ass_set_frame_size(renderer, 1280, 720)
	libass.Ass_set_fonts(renderer, "", "sans-serif", libass.ASS_FONTPROVIDER_AUTODETECT, "")

	track, err := libass.Ass_read_memory(library, data)
	if err != nil {
		return err
	}
	defer libass.Ass_free_track(track)
	image, change := libass.Ass_render_frame(renderer, track, at)
	for ; image != nil; image = image.Next() {
		// Draw image.Color() at image.Dst(), through image.Bitmap()
	}

Tracks and renderers are freed before their library. A library, and what's made with
it, is used by one goroutine at a time.

It needs libass 0.17, which make libass builds, or is installed as a package.
*/
package libass
