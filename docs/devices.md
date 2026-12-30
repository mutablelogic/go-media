# Devices

Cameras, microphones and screens are opened with the `reader` package, by giving
the name of FFmpeg's input device as the input format, and what to capture as the
URL. Options are `key=value` pairs:

```go
import (
    reader "github.com/mutablelogic/go-media/reader"
)

// The first camera, at 30 frames per second
r, err := reader.Open(ctx, "0:none", reader.WithInput("avfoundation", "framerate=30"))
if err != nil {
    return err
}
defer r.Close()
```

The segmenter takes the same options, so it can segment a microphone as it records:

```go
seg, err := segmenter.Open(ctx, ":0", 16000,
    segmenter.WithReaderOpt(reader.WithInput("avfoundation")),
    segmenter.WithMode(segmenter.ModeVADAggressive, 0, 0.01),
)
```

A device is also a source of a graph, which runs until it's cancelled.

## Listing Devices

`ListDevices` returns the input and output devices, audio and video, or those which
match a request:

```go
import (
    profile "github.com/mutablelogic/go-media/profile"
)

for _, device := range profile.ListDevices(profile.DeviceListRequest{}) {
    fmt.Println(device.Format, device.Index, device.Name, device.MediaTypes, device.IsDefault)
}
```

## Platforms

### macOS (AVFoundation)

The format is `avfoundation`. It numbers video devices and audio devices separately,
from zero. The URL is `<video>:<audio>`, either of which can be `none`, or left out for
no video:

| URL | Captures |
| --- | --- |
| `0:0` | The first camera and the first microphone |
| `0:none` | The first camera, with no audio |
| `:1` | The second microphone, with no video |

Common options include `framerate` (such as `30`), `video_size` (such as `1280x720`),
`pixel_format` (such as `uyvy422` or `nv12`) and `audio_buffer_size`.

macOS asks for permission to use the camera or microphone the first time an application,
such as your terminal, uses one.

### Linux

| Device | Format | URL |
| --- | --- | --- |
| Video4Linux2 | `v4l2` | `/dev/video0` |
| ALSA | `alsa` | `default`, or `hw:1,0` for card 1, device 0 |
| PulseAudio | `pulse` | `default`, or a source's name |

Common options for `v4l2` include `framerate`, `video_size` and `input_format`.
