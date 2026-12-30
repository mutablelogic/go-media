# Reader

A reader opens a file, URL or device, describes its streams, and reads them: as packets, to copy
them, or decoded into frames.

```go
import (
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
)

func decode(ctx context.Context, path string) error {
	r, err := reader.Open(path)
	if err != nil {
		return err
	}
	defer r.Close()

	// Decode the first video stream
	stream, exists := r.FirstStream(profile.Video)
	if !exists {
		return errors.New("there's no video")
	}
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		video := f.(*frame.VideoFrame)
		at, _ := video.Time()
		fmt.Println(at, video.Width(), video.Height())
		return nil
	})
	if err != nil {
		return err
	}
	if err := decoder.Add(stream); err != nil {
		return err
	}
	return r.Decode(ctx, nil, decoder)
}
```

To filter, resize or convert what's read, use a [graph](../graph/README.md), which has readers as its
sources. The [examples](../examples/README.md#reading) are programs which read files, streams and
devices.

## Opening

| Function | Opens |
| --- | --- |
| `Open(url)` | A path, a URL whose scheme is one of `Protocols()`, or a [device](../docs/devices.md) |
| `NewReader(r)` | An `io.Reader`. When it's also an `io.Seeker`, the reader can seek |

| Option | Description |
| --- | --- |
| `WithInput(format, options...)` | The format, when FFmpeg can't detect it, such as for raw samples or a device, and `key=value` options for the format or protocol. The format can be empty |
| `WithContinuous()` | Timestamps carry on when they jump, as those of a network stream do when its sender restarts |

```go
func raw(r io.Reader) (*reader.Reader, error) {
	return reader.NewReader(r, reader.WithInput("s16le", "sample_rate=16000", "ch_layout=mono"))
}
```

An option can't have a space in it.

## What's in it

- `Format`, `Duration` and `Streams` describe the file. A stream is a
  [profile](../profile/README.md), by its index
- `FirstStream` returns the index of the first audio, video or subtitle stream
- `FrameRate`, `Rotation`, `SampleAspectRatio` and `StartTime` describe one stream
- `Metadata()` returns the tags. Artwork and chapters are only returned by name:

```go
func artwork(r *reader.Reader) [][]byte {
	var images [][]byte
	for _, meta := range r.Metadata(gomedia.MetaArtwork) {
		images = append(images, meta.Bytes())
	}
	return images
}
```

`Duration` is zero when it isn't known, such as for a live stream.

## Packets and Frames

`Decode` reads until the end, and calls a function with each packet, a decoder's function with each
frame, or both. Either function can return `io.EOF` to stop early, which isn't an error.

- Only streams given to a decoder's `Add` are decoded. Each can have codec options, such as
  `skip_frame=nokey` for keyframes alone
- A packet or [frame](../frame/README.md) is only valid until the function returns
- Cancelling the context stops it before the next packet. A read which is waiting, such as for a
  network stream, isn't cancelled until it returns
- To copy streams without decoding them, give it a [writer](../writer/README.md#copying)'s `WritePacket`

## Seeking

`Seek` goes to the keyframe before a time, as decoding starts from one, so leave out the frames which
are too early. Times are in the stream's own timestamps, which may not start at zero:

```go
func seek(ctx context.Context, r *reader.Reader, stream int, at time.Duration, fn reader.FrameFn) error {
	at += r.StartTime(stream)
	if err := r.Seek(stream, at); err != nil {
		return err
	}
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		if t, known := f.(*frame.VideoFrame).Time(); known && t < at {
			return nil
		}
		return fn(f)
	})
	if err != nil {
		return err
	}
	if err := decoder.Add(stream); err != nil {
		return err
	}
	return r.Decode(ctx, nil, decoder)
}
```

`Decode` carries on from where the reader is, so call `Seek` to read a file again.
