# Player

Plays video and audio in a window and through the speakers, with [SDL 3](https://www.libsdl.org/), and draws subtitles
with [libass](https://github.com/libass/libass). SDL has to be installed: see [Lower-Level Bindings](../README.md#lower-level-bindings).

```go
package main

import (
	"context"
	"fmt"
	"os"

	player "github.com/mutablelogic/go-media/player"
	reader "github.com/mutablelogic/go-media/reader"
)

func run() error {
	r, err := reader.Open(context.Background(), "video.mp4")
	if err != nil {
		return err
	}
	defer r.Close()

	p, err := player.New(player.WithTitle("video.mp4"))
	if err != nil {
		return err
	}
	defer p.Close()
	return p.Play(context.Background(), r)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
```

Call `New`, `Play`, `Run` and `Close` from `main`, not from another goroutine: the operating system only allows windows
on the main thread. The other methods can be called from any goroutine.

`Play` returns once everything has been played, or the window is closed, which isn't an error. It plays the best video
and audio streams, or those whose indexes it's given. The window is shown for sound without video too, for its keys.

## Controls

| Key | Method | What it does |
| --- | --- | --- |
| Space | `Pause` | Pauses, or goes on |
| Left, right | `Seek` | Goes back or forward ten seconds |
| Up, down, mouse wheel | `SetVolume` | Changes the volume, from 0 to 1 |
| S | `SetSubtitles` | Shows the subtitles, or hides them. With shift, shows the next ones |
| F, double click | `SetFullscreen` | Fills the display, or goes back. Escape goes back too |
| Q | Cancel the context | Stops |

`Position` returns the position which is playing.

## Subtitles

`Play` doesn't show subtitles at first, unless it's given their stream. They can be changed while it plays:

```go
if stream, exists := r.BestStream(profile.Subtitle); exists {
	err = p.SetSubtitles(stream)
}
err = p.SetSubtitles(player.NoSubtitles)
```

`LoadSubtitles` shows those of another file, over what's playing or is played next:

```go
srt, err := reader.Open(ctx, "video.srt")
if err != nil {
	return err
}
defer srt.Close()
id, err := p.LoadSubtitles(ctx, srt)
```

`SetSubtitles(id)` shows them again after others.

The key shows the best stream first, but not one which is only for what's said in another language. `WithSubtitlesFunc`
sets a function which is told what the key has changed to, such as to print it.

- Text, such as SRT, WebVTT and ASS with its styles, is drawn at the window's resolution
- Pictures, such as those of a DVD or Blu-ray disc, are drawn where they say
- Fonts which are attached to a Matroska file are used, and otherwise the system's

## Graphs and Other Frames

`Run` calls a function in another goroutine, and plays the frames which that gives to `Frame`, such as from a
[graph](../graph/README.md):

```go
g.AddSource("in", r)
g.AddFrameTarget("player", p.Frame)
g.Parse("[in:v]hflip[player:0];[in:a]loudnorm[player:1]")
err := p.Run(ctx, g.Run)
```

- One video stream and one audio stream are played, at the frames' own times
- `Frame` takes subtitles too, such as from a decoder, and `SetSubtitles` shows those of a stream once there are some
- `Frame` waits when enough is queued, so the function runs at the speed it's played
- `Seek` is only for `Play`

## Notes

- Video follows the sound, or the time when there's no sound. Pictures which are late are left out
- A slow network pauses it until there's more. For a live stream, open the reader with `WithContinuous`, so that
  it carries on when the sender restarts
- HDR10 video is mapped to the brightness of an SDR display when it's drawn with Metal, and otherwise may look
  pale. HLG is shown as it is
- A photo is one picture, so it's only shown for a moment
- After a seek, a subtitle which had started by then may not be shown, unless it has been read before
- Video isn't decoded by hardware
