# Profile

A profile is how a stream is encoded: its codec, and options such as its bitrate and size. The package
also has the formats of files, and lists what FFmpeg was built with.

```go
import (
	profile "github.com/mutablelogic/go-media/profile"
)

func video() (*profile.VideoProfile, error) {
	p, err := profile.NewVideoProfile("mpeg4")
	if err != nil {
		return nil, err
	}
	return p, errors.Join(
		p.Set(profile.OptionWidth, 1280),
		p.Set(profile.OptionHeight, 720),
		p.Set(profile.OptionPixelFormat, "yuv420p"),
		p.Set(profile.OptionFrameRate, 25),
		p.Set(profile.OptionVideoBitrate, 2_000_000),
	)
}
```

## Profiles

| Type | Is for |
| --- | --- |
| `AudioProfile`, `VideoProfile`, `SubtitleProfile` | Encoding a stream, made with the name of an encoder |
| `StreamProfile` | A stream of a [reader](../reader/README.md), whose codec can't be changed. Give it to a [writer](../writer/README.md#copying) to copy the stream |

`Set` sets an option, or removes it when the value is nil. An option which the codec doesn't have, or a
value which isn't valid, is an error, and leaves the profile as it was. The options are:

- The package's own, such as `OptionSampleRate`, `OptionChannelLayout` or `OptionColorSpace`. HDR10's
  metadata is `OptionMasteringDisplay` and `OptionContentLight`, as text in the form which `libx265` takes
- The codec's, by FFmpeg's names, such as `preset` and `crf` for `libx264`

What a profile needs depends on what it's for:

- A writer needs the sample rate, sample format and channel layout of audio, and the size, pixel format and
  frame rate of video
- A [graph](../graph/README.md#targets) only needs the codec, as the rest is from its frames

## Outputs

An `Output` is the format of a file which is written:

```go
func output(path string) (*profile.Output, error) {
	o, err := profile.OutputForFile(path) // Or OutputWithName("mp4")
	if err != nil {
		return nil, err
	}
	if o.Format == "mp4" {
		// The index is at the start, so a browser plays it as it downloads
		return o, o.Set("movflags", "faststart")
	}
	return o, nil
}
```

- `Supports` returns whether it can have a stream, such as one of a reader's to copy
- `SupportsArtwork` returns whether it can have artwork, with the options which are set
- `OutputWithName` returns nil when there's no format with the name

The names are FFmpeg's, so MKV is `matroska`, and M4A is `ipod`.

## Lists

| Function | Lists |
| --- | --- |
| `ListCodecs`, `GetCodec` | Encoders and decoders |
| `ListFormats`, `GetFormat` | Formats which can be read or written |
| `ListDevices` | Cameras, microphones and screens: see [docs/devices.md](../docs/devices.md) |
| `ListPixelFormats`, `ListSampleFormats`, `ListChannelLayouts` | Formats of video and audio |

Which codecs there are depends on how FFmpeg was built: `libx264` is only there when it was built with it.
Each list takes a request, to filter it, and codecs and formats have their options:

```go
func options(name string) error {
	codec, err := profile.GetCodec(name, profile.CodecGetRequest{})
	if err != nil {
		return err
	}
	for _, option := range codec.Opts {
		fmt.Println(option.Name, option.Type, option.Default, option.Description)
	}
	return nil
}
```

## JSON

Profiles, outputs and lists are written and read with `encoding/json`. To store the settings for a file,
put its output and profiles in a struct:

```go
type Settings struct {
	Output *profile.Output       `json:"output"`
	Video  *profile.VideoProfile `json:"video,omitempty"`
	Audio  *profile.AudioProfile `json:"audio,omitempty"`
}

func save(path string, settings Settings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
```

```json
{
  "output": {
    "format": "mp4",
    "options": {"movflags": "faststart"}
  },
  "video": {
    "codec": "mpeg4",
    "video_bitrate": 2000000,
    "width": 1280,
    "height": 720,
    "pixel_format": "yuv420p",
    "frame_rate": 25
  },
  "audio": {
    "codec": "aac",
    "audio_bitrate": 128000,
    "sample_rate": 48000,
    "sample_format": "fltp",
    "channel_layout": "stereo",
    "options": {"aac_coder": "fast"}
  }
}
```

Profiles which are read are ready to use, such as to create a file:

```go
func create(ctx context.Context, path, settings string) (*writer.Writer, error) {
	data, err := os.ReadFile(settings)
	if err != nil {
		return nil, err
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	var opts []writer.Opt
	if s.Video != nil {
		opts = append(opts, writer.WithProfile(1, s.Video))
	}
	if s.Audio != nil {
		opts = append(opts, writer.WithProfile(2, s.Audio))
	}
	return writer.Create(ctx, path, s.Output, opts...)
}
```

- `options` has the codec's or format's own options, by FFmpeg's names
- Reading is an error when the codec or format isn't built in, or the codec is of another type, such as
  a video codec for an `AudioProfile`
- An option which the codec or format doesn't have is an error when the writer is created, not when
  it's read

A reader's streams can be written too, to describe a file. `ProfileMeta` reads a stream of any type, but
not the profiles above:

```go
func describe(r *reader.Reader) error {
	for _, stream := range r.Streams() {
		data, err := json.Marshal(stream)
		if err != nil {
			return err
		}
		var meta profile.ProfileMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			return err
		}
		if meta.Codec == nil {
			fmt.Println(meta.Type) // Such as data, or a codec which isn't known
			continue
		}
		fmt.Println(meta.Type, meta.Codec.Name)
	}
	return nil
}
```
