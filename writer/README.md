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
func encode(ctx context.Context, path string, samples []float32) (result error) {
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
	w, err := writer.Create(ctx, path, profile.OutputWithName("ipod"), writer.WithProfile(0, audio))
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
| `WithHardware(device)` | The [device](#encoding-on-a-device) which hardware encoders use |

A writer without any streams doesn't open its file until `Open` gives it them, as a graph does.

`Create` and `Open` stop when their context is cancelled, such as while a server doesn't answer. It's
only for opening the output: a write which is waiting isn't stopped.

## Encoding

`Encode` takes frames which are made, as above, or which a [reader](../reader/README.md) decodes. This
converts a file's audio to another format, such as FLAC:

```go
func convert(ctx context.Context, r *reader.Reader, to string) (result error) {
	index, exists := r.BestStream(profile.Audio)
	if !exists {
		return errors.New("there's no audio")
	}
	audio, err := profile.NewAudioProfile("flac")
	if err != nil {
		return err
	}
	if err := errors.Join(
		audio.Set(profile.OptionSampleRate, 48000),
		audio.Set(profile.OptionSampleFormat, "s16"),
		audio.Set(profile.OptionChannelLayout, "stereo"),
	); err != nil {
		return err
	}
	w, err := writer.Create(ctx, to, profile.OutputWithName("flac"), writer.WithProfile(0, audio))
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, w.Close()) }()

	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		f.(*frame.AudioFrame).SetStream(0) // The writer's stream, not the reader's
		return w.Encode(f)
	})
	if err != nil {
		return err
	}
	if err := decoder.Add(index); err != nil {
		return err
	}
	return r.Decode(ctx, nil, decoder)
}
```

- A frame's `Stream` is the id of the writer's stream it's for
- Frames are [converted](#resampling) to what the profile has, so they can be of any format
- **The timestamps of audio and video frames aren't used**: each follows the one before it, at the profile's
  frame rate or sample rate. A gap between frames is lost, and video whose frame rate isn't the profile's
  plays at another speed, so use a graph for those
- With several streams, encode their frames in turn, such as a second of each, as packets are kept in
  memory until the other streams have caught up
- An encoder keeps some frames back. `Close` writes them, or `Flush` does when one stream ends early, and
  then the stream takes no more
- HDR10 video loses its mastering display and light level metadata, which a display uses to show its
  brightness. [Copy](#copying) the stream to keep them

The [profile](../profile/README.md) has the bitrate, and options such as `preset` and `crf`.

### Encoding on a Device

A profile's encoder may be a hardware one, such as `h264_nvenc`, `hevc_vaapi` or `h264_videotoolbox`. With
`WithHardware`, video which is decoded on the same [device](../hardware/README.md) is encoded there, without being
copied to memory:

```go
func transcode(ctx context.Context, r *reader.Reader, to string, video *profile.VideoProfile) (result error) {
	index, exists := r.BestStream(profile.Video)
	if !exists {
		return errors.New("there's no video")
	}
	device, err := hardware.Default()
	if err != nil {
		return err
	}
	defer device.Close()
	w, err := writer.Create(ctx, to, profile.OutputWithName("mp4"), writer.WithProfile(0, video), writer.WithHardware(device))
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, w.Close()) }()

	// The encoder keeps some of the decoder's frames
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		f.(*frame.VideoFrame).SetStream(0)
		return w.Encode(f)
	}, reader.WithHardware(device), reader.WithExtraFrames(16))
	if err != nil {
		return err
	}
	if err := decoder.Add(index); err != nil {
		return err
	}
	return r.Decode(ctx, nil, decoder)
}
```

- Frames which aren't on the device, or are of another size, pixel format or color range than the profile's, are
  converted in memory and copied to it
- Without `WithHardware`, an encoder which only takes frames on a device, such as those of VAAPI, Vulkan and Direct3D 12,
  uses the first device of its type. Others take them from memory
- Software encoders don't use the device, and it's an error when it isn't of a type which the encoder needs
- The profile's pixel format is that of the pixels, such as `nv12`, or `p010le` for 10-bit, and is `nv12` in place of
  `yuv420p`
- A graph's target gives an encoder which only takes frames on a device `nv12`, or `p010le` for 10-bit if it can encode
  it, and FFV1 some others. To keep more color, such as 4:4:4, set the profile's pixel format
- The writer's `Hardware(stream)` returns the device whose frames an encoder takes
- `Accepts(stream, frame)` returns whether an encoder takes a device's frame as it is, without a copy
- `Codecs` of a device lists the encoders which work with it

A profile can also [choose its encoder](../profile/README.md#hardware), such as `h264` with `auto`. The writer opens
each until one can be, those for the device of `WithHardware` first. `Streams` has the profile with the encoder and device
which were chosen, and `Chosen(stream)` also why others weren't.

### Subtitles

Text [subtitles](../frame/README.md#subtitles) are encoded with the format's own codec, whether they're made or
decoded from another format. Their timestamps are used, unlike those of audio and video:

```go
func create(ctx context.Context, path string) (*writer.Writer, error) {
	subtitles, err := profile.NewSubtitleProfile("srt")
	if err != nil {
		return nil, err
	}
	return writer.Create(ctx, path, profile.OutputWithName("srt"), writer.WithProfile(0, subtitles))
}
```

| Format | Codec |
| --- | --- |
| `srt`, `webvtt`, `ass` | `srt`, `webvtt`, `ass` |
| `mp4` | `mov_text` |
| `matroska` | `srt` or `ass` |

A subtitle without an end is shown until the next one, or for five seconds if it's the last. It's written once the
next is encoded, and one without any `Rects` clears the screen.

Every subtitle has the default style, and a screen of 384x288, which the positions and sizes in ASS events are
relative to. [Copy](#copying) the subtitles of an ASS file, as those which are positioned for another size may be
off the screen when they're encoded.

## Copying

A stream of a reader is copied when it's given as the profile. It's faster than encoding, and nothing is
lost:

```go
func remux(ctx context.Context, from, to string) error {
	r, err := reader.Open(ctx, from)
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
	w, err := writer.Create(ctx, to, output, opts...)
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
- Artwork is an error for a format which can't have it, which `SupportsArtwork` of the output returns, such as
  a fragmented MP4. So is a type of image which it can't have, before the file is opened:

| Format | Artwork |
| --- | --- |
| MP3, AIFF, Ogg | JPEG, PNG, GIF, BMP or WebP. AIFF needs its option `write_id3v2` |
| FLAC | JPEG, PNG, BMP or WebP |
| MP4, M4A, F4V | JPEG, PNG or BMP |
| Matroska | JPEG, PNG or GIF |
| WTV | One JPEG |

## Resampling

A writer converts frames itself, and a graph does with `aresample`, `aformat` and `scale`. To convert them
without either, use a `Resampler`. Its target is a profile's parameters, such as 16 kHz mono samples, which
speech recognition takes:

```go
func resample(ctx context.Context, r *reader.Reader, stream int, fn func([]float32) error) error {
	target, err := profile.NewAudioProfile("pcm_f32le")
	if err != nil {
		return err
	}
	if err := errors.Join(
		target.Set(profile.OptionSampleRate, 16000),
		target.Set(profile.OptionSampleFormat, "flt"),
		target.Set(profile.OptionChannelLayout, "mono"),
	); err != nil {
		return err
	}
	resampler, err := writer.NewResampler(target.Par(), 0, *target.TimeBase())
	if err != nil {
		return err
	}
	defer resampler.Close()

	output := func(f frame.Frame) error {
		audio := f.(*frame.AudioFrame)
		return fn(audio.Float32(0)[:audio.NumSamples()])
	}
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		return resampler.Process(f, output)
	})
	if err != nil {
		return err
	}
	if err := decoder.Add(stream); err != nil {
		return err
	}
	if err := r.Decode(ctx, nil, decoder); err != nil {
		return err
	}

	// The samples which are left
	return resampler.Process(nil, output)
}
```

| Media | Converts |
| --- | --- |
| Audio | The sample rate, sample format and channels. The second argument is the number of samples in each frame, or zero for any number |
| Video | The size, pixel format, and color space and range. The third argument is the timebase, which is one over the frame rate |

- One frame may give none, one or several. The last frame of audio may be shorter
- A frame is reused for the next, so copy the samples to keep them
- The format of the source can change between frames, such as when a second file follows the first
- Video is scaled without keeping its aspect ratio, and frames aren't added or left out to change the
  frame rate: use a graph's `fps` for that
- Timestamps are replaced: they start at zero, and count samples or frames

## Encoding to Packets

`Encoder` encodes frames without a file, such as to send the packets over a network. It doesn't convert
frames, so give it those of a `Resampler`, with the number of samples the codec needs:

```go
func packets(samples []float32, fn writer.PacketFn) error {
	audio, err := profile.NewAudioProfile("aac")
	if err != nil {
		return err
	}
	if err := errors.Join(
		audio.Set(profile.OptionSampleRate, 48000),
		audio.Set(profile.OptionSampleFormat, "fltp"),
		audio.Set(profile.OptionChannelLayout, "stereo"),
	); err != nil {
		return err
	}
	encoder, err := writer.NewEncoder(fn)
	if err != nil {
		return err
	}
	defer encoder.Close()
	if err := encoder.Add(0, audio); err != nil {
		return err
	}
	resampler, err := writer.NewResampler(audio.Par(), encoder.FrameSize(0), *audio.TimeBase())
	if err != nil {
		return err
	}
	defer resampler.Close()

	// Mono samples, at 16 kHz
	f, err := frame.NewAudioFrame(0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.FromFloat32(samples, 16000, 1); err != nil {
		return err
	}
	if err := resampler.Process(f, encoder.Encode); err != nil {
		return err
	}

	// What's left in the resampler, and then in the encoder
	if err := resampler.Process(nil, encoder.Encode); err != nil {
		return err
	}
	return encoder.Flush(0)
}
```

- **The function is also called with a nil packet**, after the packets of each call to `Encode` or `Flush`,
  so check for one:

```go
func write(w io.Writer) writer.PacketFn {
	return func(packet *ff.AVPacket) error {
		if packet == nil {
			return nil
		}
		_, err := w.Write(packet.Bytes())
		return err
	}
}
```

- A [packet](../reader/README.md#packets) is only valid until the function returns, and its times are in
  its own `TimeBase`
- `Par` returns the parameters a decoder needs, with what the codec adds, such as AAC's configuration.
  Free them with `ff.AVCodec_parameters_free`
