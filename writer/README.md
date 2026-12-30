# Writer

A writer makes a file, or writes to a URL or an `io.Writer`. Each of its streams is encoded from
frames, or copied from a reader without encoding it again.

```go
import (
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	writer "github.com/mutablelogic/go-media/writer"
)

// Write stereo samples as M4A
func encode(path string, samples []float32) (result error) {
	audio, err := profile.NewAudioProfile("aac")
	if err != nil {
		return err
	}
	if err := errors.Join(
		audio.Set(profile.OptionSampleRate, 44100),
		audio.Set(profile.OptionSampleFormat, "fltp"),
		audio.Set(profile.OptionChannelLayout, "stereo"),
	); err != nil {
		return err
	}
	w, err := writer.Create(path, profile.OutputWithName("ipod"), writer.WithProfile(0, audio))
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, w.Close()) }()

	f, err := frame.NewAudioFrame(0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.FromFloat32(samples, 44100, 2); err != nil {
		return err
	}
	return w.Encode(f)
}
```

`Close` completes the file, so check its error.

To convert a file, use a [graph](../graph/README.md), which has writers as its targets, and keeps the
timestamps of its frames. The [examples](../examples/README.md#writing) are programs which write files
and streams.

## Creating

`Create` takes a path or URL, and `NewWriter` an `io.Writer`. Some formats, such as MP4, need one which
is also an `io.Seeker`. Both take the output's format, from `profile.OutputWithName("mp4")`, or
`profile.OutputForFile("video.mp4")` for a file's extension.

| Option | Description |
| --- | --- |
| `WithProfile(id, profile)` | Add a stream, which is encoded with a [profile](../profile/README.md), or copied when it's a reader's |
| `WithMetadata(meta...)` | Add tags, artwork and chapters |

A writer without any streams doesn't open its file until `Open` gives it them, as a graph does.

## Encoding

A frame's `Stream` is the id of the stream it's for.

- Frames are converted to the profile's size, and pixel or sample format. The size doesn't keep the
  aspect ratio
- An audio frame can have any number of samples, which are divided into those the codec needs
- **The timestamps of frames aren't used**: each follows the one before it, at the profile's frame rate or
  sample rate. A gap between frames is lost, so use a graph for frames from a file or device

## Copying

A stream of a reader is copied when it's given as the profile. It's faster than encoding, and nothing is
lost:

```go
func remux(ctx context.Context, from, to string) error {
	r, err := reader.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	output, err := profile.OutputForFile(to)
	if err != nil {
		return err
	}

	// The streams which the format can have, and the tags
	opts := []writer.Opt{writer.WithMetadata(r.Metadata()...)}
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		if output.Supports(streams[index]) {
			opts = append(opts, writer.WithProfile(index, streams[index]))
		}
	}
	w, err := writer.Create(to, output, opts...)
	if err != nil {
		return err
	}
	return errors.Join(r.Decode(ctx, w.WritePacket, nil), w.Close())
}
```

- The output can't be the file which is being read
- One writer can have streams which are copied and others which are encoded. The copied ones are from
  one reader, which stays open until the writer is closed

## Tags, Artwork and Chapters

```go
func metadata(cover []byte) writer.Opt {
	return writer.WithMetadata(
		gomedia.NewMetadata("title", "A Title"),
		gomedia.NewMetadata(gomedia.MetaArtwork, cover),
		gomedia.NewMetadata(gomedia.MetaChapter, gomedia.Chapter{
			Start: 0, End: 90 * time.Second, Metadata: map[string]string{"title": "Introduction"},
		}),
	)
}
```

- Which tags are kept depends on the format, and one it can't have is left out without an error
- Artwork is an error for a format which can't have it, which `SupportsArtwork` of the output returns.
  Matroska's can be JPEG, PNG or GIF

## Lower Level

`Encoder` encodes frames into packets, without a file, and `Resampler` converts frames to a codec's
format. A writer uses both.
