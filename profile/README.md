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

- The package's own, such as `OptionSampleRate`, `OptionChannelLayout` or `OptionColorSpace`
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
- `SupportsArtwork` returns whether it can have artwork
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

Profiles, outputs and lists are written and read with `encoding/json`, so settings can be stored:

```json
{"codec": "libx264", "video_bitrate": 2000000, "width": 1280, "height": 720, "options": {"preset": "fast"}}
```

Reading a profile is an error when its codec isn't built in.
