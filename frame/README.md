# Frame

A frame is a picture, some samples of audio, or a subtitle. A [reader](../reader/README.md) or a
[graph](../graph/README.md) passes them to a function, and a [writer](../writer/README.md) encodes them.

```go
import (
	frame "github.com/mutablelogic/go-media/frame"
)

func print(f frame.Frame) error {
	switch f := f.(type) {
	case *frame.VideoFrame:
		at, _ := f.Time()
		fmt.Println("video", f.Stream(), at, f.Width(), f.Height(), f.PixFmt())
	case *frame.AudioFrame:
		at, _ := f.Time()
		fmt.Println("audio", f.Stream(), at, f.NumSamples(), f.SampleRate(), f.SampleFormat())
	case *frame.SubtitleFrame:
		fmt.Println("subtitle", f.Stream())
	}
	return nil
}
```

**A frame which is passed to a function is only valid until it returns**, and so are its samples and
pixels. Copy what's needed later. Close a frame which was made with `NewVideoFrame` or `NewAudioFrame`.

`Time` is in the stream's own timestamps, which may not start at zero. `Metadata` returns what a graph's
filters measure, such as `ebur128` for loudness.

## Pictures

`Image` returns a video frame as a Go image:

```go
func save(f *frame.VideoFrame, w io.Writer) error {
	img, err := f.Image(frame.WithRGB(), frame.WithImageSize(640, 0))
	if err != nil {
		return err
	}
	return jpeg.Encode(w, img, nil)
}
```

| Option | Description |
| --- | --- |
| `WithRGB()` | Convert to RGB, by the frame's color space and range. Without it, the colors of most video aren't quite right |
| `WithSquarePixels()` | Scale to the size it's displayed at, for video whose pixels aren't square |
| `WithImageSize(width, height)` | Scale to a size. Either can be zero, to keep the aspect ratio |

Without options, the image may share the frame's pixels, so it's only valid as long as the frame is.
Video from a phone may be stored sideways, which `Rotation` of the reader returns. A graph turns it upright.

`FromImage` copies an image to a frame, to encode it. It takes `*image.RGBA`, `*image.NRGBA`, `*image.Gray`,
`*image.YCbCr` and `*frame.RGB24`, so draw any other type of image to one of these first.

## Samples

`FromFloat32` and `FromInt16` copy samples to a frame, with their channels interleaved:

```go
func silence(seconds int) (*frame.AudioFrame, error) {
	f, err := frame.NewAudioFrame(0) // The writer's stream
	if err != nil {
		return nil, err
	}
	if err := f.FromFloat32(make([]float32, seconds*44100*2), 44100, 2); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}
```

`Float32` and `Int16` return a frame's samples, when `SampleFormat` is one of these:

| Formats | Samples |
| --- | --- |
| `flt`, `s16` | Every channel, interleaved, in plane 0 |
| `fltp`, `s16p` | One channel in each plane |

Decoders have many formats, so use a graph to convert them to one, with
`aformat=sample_fmts=flt:channel_layouts=stereo`, for example. A plane may be longer than its samples, so
take the first `NumSamples` of it, times the number of channels when they're interleaved.

## Subtitles

A subtitle frame has zero or more `Rects`, each of which is text or a picture. Its time isn't set, so take it
from the [packet](../reader/README.md#packets), which `Decode` passes just before the frame:

```go
func subtitles(ctx context.Context, r *reader.Reader) error {
	stream, exists := r.FirstStream(profile.Subtitle)
	if !exists {
		return errors.New("there are no subtitles")
	}
	var at time.Duration
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		for _, rect := range f.(*frame.SubtitleFrame).Rects() {
			if rect.Type() == ff.SUBTITLE_BITMAP {
				continue
			}
			// The text is the last of nine fields
			fields := strings.SplitN(rect.Text(), ",", 9)
			fmt.Println(at, fields[len(fields)-1])
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := decoder.Add(stream); err != nil {
		return err
	}
	return r.Decode(ctx, func(packet *reader.Packet) error {
		if packet.StreamIndex() == stream {
			at, _ = r.PacketTime(packet)
		}
		return nil
	}, decoder)
}
```

| Type | From | Has |
| --- | --- | --- |
| `ff.SUBTITLE_ASS` | Text, such as SRT, WebVTT or MP4's | `Text`, as an event of the ASS format: `0,0,Default,,0,0,0,,Hello, {\i1}world{\i0}`. Its styles are in braces, and `\N` is a new line |
| `ff.SUBTITLE_BITMAP` | Pictures, such as a DVD's or a Blu-ray's | `X`, `Y`, `Width`, `Height` and `Data` |

- A frame without any `Rects` clears the screen, as Blu-ray's do
- How long text is shown for is the packet's `Duration`, in units of the stream's timebase. It's zero for
  Blu-ray's pictures, which are shown until the next frame replaces or clears them
- To put subtitles in another file, [copy](../writer/README.md#copying) their stream. A writer can't encode
  subtitles in formats such as SRT and WebVTT, and a graph doesn't have them
