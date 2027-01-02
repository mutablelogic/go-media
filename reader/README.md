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
	r, err := reader.Open(ctx, path)
	if err != nil {
		return err
	}
	defer r.Close()

	// Decode the best video stream
	stream, exists := r.BestStream(profile.Video)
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
| `Open(ctx, url)` | A path, a URL whose scheme is one of `Protocols()`, or a [device](../docs/devices.md) |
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

## Properties

- `Format`, `Duration` and `Streams` describe the file. A stream is a
  [profile](../profile/README.md), by its index
- `BestStream` returns the index of the audio, video or subtitle stream which a player would choose:
  the default one, and then the one with the highest bitrate, or the largest picture. Give it the index of
  the video to get the audio of the same program, such as in a recording of television
- `BestStreamOf` chooses from some of the streams
- `FirstStream` returns the index of the first one
- `FrameRate`, `Rotation`, `Mirrored`, `SampleAspectRatio` and `StartTime` describe one stream
- `Rotation` is in degrees clockwise, after the picture is mirrored when `Mirrored` is true. When the file
  doesn't say, it's from the first picture, such as a photo's EXIF orientation, unless the input can't seek
- `Color` is a video stream's color, and its HDR10 metadata, which is also from the first picture when the
  file doesn't say
- `LookAhead` finds that first picture with a context, for a network which may be slow
- `Attachments` returns the files which are attached to a Matroska file, such as fonts for its subtitles, which
  `IsFont` is true for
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

## Reading

`Decode` reads until the end, and calls a function with each packet, a decoder's function with each
frame, or both. Either function can return `io.EOF` to stop early, which isn't an error.

- Only streams given to a decoder's `Add` are decoded. Each can have codec options, such as
  `skip_frame=nokey` for keyframes alone
- Without a function for packets, the other streams of an HLS playlist, such as its other qualities, aren't
  downloaded. A later call can decode them, but not from some live streams
- A packet or [frame](../frame/README.md) is only valid until the function returns
- Cancelling the context stops it, also while it waits for a network stream, after which it can only be
  read again from a `Seek`. An `io.Reader` which is waiting isn't stopped, and nor may a device be
- `WithInput("", "rw_timeout=10000000")` returns an error when a network stream sends nothing for ten
  seconds, while it's being opened as well. It's in microseconds, and is `timeout` for RTSP and UDP

## Decoding on a Device

With `WithHardware`, video is decoded on a [device](../hardware/README.md), such as a GPU, or in software when there's no
device or it can't decode the stream:

```go
decoder, err := reader.NewDecoder(func(f frame.Frame) error {
	video := f.(*frame.VideoFrame)
	fmt.Println(video.HardwareType(), video.SoftwareFormat())
	return nil
}, reader.WithHardware(nil))
```

| Option | Description |
| --- | --- |
| `WithHardware(device, streams...)` | The device, or the first which FFmpeg can decode the codec with when it's nil, and the streams which are decoded on it, or every one when there are none |
| `WithRequired()` | It's an error when a stream can't be decoded on the device |
| `WithDownload()` | Frames are copied to memory |
| `WithExtraFrames(n)` | How many frames are kept after the function returns, such as by an encoder, as some devices have a fixed number |

- The decoder's `Hardware(stream)` returns the device its last frame was decoded on, or an error which says why it was in
  software
- Frames stay on the device, and have no pixels in memory, until they're [downloaded](../frame/README.md#on-a-device).
  In memory they're usually `nv12`, or `p010le` for 10-bit, rather than software's `yuv420p`
- A nil device is opened for each call of `Decode`. To seek often, open one first, and close it after the last
- Whether a device can decode a stream depends on its profile, size and pixel format, and is found by trying
- When a device gives no frames from the first 64 packets, or 64 MiB, and software can, it's in software from the
  start of the stream. Other streams, such as the sound, aren't held back until then
- Codec options given to `Add` can be of any decoder for the codec. AV1 has one for a device, `av1`, and another for
  software, `libdav1d`, and each ignores the other's
- A stream which changes to something the device can't decode may be an error: AV1 is, and the others carry on in software

## Packets

A packet is a piece of one stream as it's stored, still encoded: usually one picture, or a few
milliseconds of audio. Reading packets alone is much faster than decoding, and is enough to copy
streams, or to find sizes, bitrates and keyframes:

```go
import (
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

func keyframes(ctx context.Context, r *reader.Reader, stream int) error {
	return r.Decode(ctx, func(packet *reader.Packet) error {
		if packet.StreamIndex() != stream || packet.Flags()&ff.AV_PKT_FLAG_KEY == 0 {
			return nil
		}
		if at, known := r.PacketTime(packet); known {
			fmt.Println(at, packet.Size())
		}
		return nil
	}, nil)
}
```

| Method | Returns |
| --- | --- |
| `StreamIndex()` | The index of its stream, as in `Streams` |
| `Size()`, `Bytes()` | The size of its data, and a copy of the data |
| `Pts()`, `Dts()`, `Duration()` | When it's shown, when it's decoded and for how long, in units of the stream's timebase. The reader's `PacketTime` returns when it's decoded as a `time.Duration` |
| `Flags()` | `ff.AV_PKT_FLAG_KEY` when decoding can start from it, and `ff.AV_PKT_FLAG_CORRUPT` when it's damaged |
| `Pos()` | Where it is in the file, in bytes, or -1 when that isn't known |

- Packets of every stream are passed, in the order of the file, so the streams are interleaved
- Video is stored in the order it's decoded, so its `Pts` can go backwards, but its `Dts` doesn't
- To keep a packet after the function returns, use `ff.AVCodec_packet_clone`, and free the copy with
  `ff.AVCodec_packet_free`
- To copy streams to another file, pass a [writer](../writer/README.md#copying)'s `WritePacket` as the
  function

## Seeking

`Seek` goes to the keyframe before a time, as decoding starts from one, so leave out the frames which
are too early. Times are in the stream's own timestamps, which may not start at zero:

```go
func seek(ctx context.Context, r *reader.Reader, stream int, at time.Duration, fn reader.FrameFn) error {
	at += r.StartTime(stream)
	if err := r.Seek(ctx, stream, at); err != nil {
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
