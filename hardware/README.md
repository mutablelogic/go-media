# Hardware

Finds the GPUs and other devices which FFmpeg can decode, filter and encode with, and which codecs each works with.

```go
package main

import (
	"fmt"
	"os"

	hardware "github.com/mutablelogic/go-media/hardware"
)

func main() {
	device, err := hardware.Default()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer device.Close()

	fmt.Println(device.Type(), device.Info().Description)
	for _, codec := range device.Codecs() {
		fmt.Println(codec.Name, codec.Encoder, codec.Formats)
	}
}
```

`go run ./examples/list hardware` prints the same for every device.

## Devices

| Function | What it does |
| --- | --- |
| `Types` | The types of device FFmpeg is built with, whether or not there's one here |
| `Devices` | The devices which can be used here |
| `Default` | Opens the first which can be used |
| `DefaultDecoder` | Opens the first whose type FFmpeg can decode a codec with |
| `DefaultEncoder` | Opens the first whose frames an encoder takes |
| `Open` | Opens one by its type, and its name if there's more than one |

| Platform | What `Default` tries, in order |
| --- | --- |
| Linux | `CUDA`, `VAAPI`, `QSV`, `Vulkan` |
| macOS | `VideoToolbox` |
| Windows | `CUDA`, `D3D12VA`, `D3D11VA`, `QSV`, `AMF`, `Vulkan` |

- A device's name is a GPU's index, such as `"0"`, or for VAAPI a file, such as `"/dev/dri/renderD128"`
- A GPU is in `Devices` once for each type it can be used as
- `Devices` has one device for `QSV`, which is the first Intel GPU. To open another, name it with an option:
  `Open(hardware.QSV, "", hardware.WithOption("child_device", "/dev/dri/renderD129"))`
- A device is tested by making a frame on it, as some open but can't. FFmpeg can't say which frames a few types make, such
  as `dxva2`, so those aren't tested
- `Default` leaves out a driver which uses the CPU, such as Mesa's `llvmpipe`. `Devices` has it, with `Software` set
- The error says why there's no device, such as `Cannot load libcuda.so.1` in a container which has no GPU. It's
  `media.ErrNotFound`, or `media.ErrNotImplemented` when FFmpeg isn't built with the type

[Building the Libraries](../docs/building.md) has what FFmpeg needs to be built with each type.

## Codecs

`Codecs` decodes and encodes a picture with each codec which says it uses the type of device, and returns those which work,
with their pixel formats: `nv12` is 8-bit, and `p010le` is 10-bit. It can take a few seconds the first time, and is
remembered until the device is closed. A codec which is busy, such as when a GPU has no sessions left, isn't found: open
the device again to look again.

A device may have no codecs. An NVIDIA Jetson Orin's CUDA device only works with filters.

The pictures are in [samples](samples), so a decoder of anything other than H.264, HEVC, AV1, VP8, VP9, MPEG-2, MPEG-4
and Motion JPEG isn't found. Each is the first frame of FFmpeg's `testsrc`, 256 pixels square.

## Sharing a Device

Any decoder, filter or encoder which uses a device keeps it open, so `Close` can be called before they're closed. `Context`
returns a reference to FFmpeg's device, for use with the
[bindings](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/ffmpeg80). Release it with `AVUtil_buffer_unref`.

`Decoder` returns the decoder for a codec which uses the device's type. A [reader](../reader/README.md#decoding-on-a-device)
decodes with it. `Encoder` returns the format of the device's frames when an encoder takes them, and a
[writer](../writer/README.md#encoding-on-a-device) encodes them.

`FramesContext` returns a pool of frames on the device, which [`UploadTo`](../frame/README.md#on-a-device) copies pictures to. For
VideoToolbox, `WithColorRange(ff.AVCOL_RANGE_JPEG)` makes it one for full-range pictures.
