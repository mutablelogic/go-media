# go-media

[![Test](https://github.com/mutablelogic/go-media/actions/workflows/test.yaml/badge.svg)](https://github.com/mutablelogic/go-media/actions/workflows/test.yaml)
[![Go Reference](https://pkg.go.dev/badge/github.com/mutablelogic/go-media.svg)](https://pkg.go.dev/github.com/mutablelogic/go-media)

A Go library for audio and video: bindings for FFmpeg, Chromaprint, libexif, libheif, LibRaw,
libfvad, libass and SDL, with higher-level packages for reading, decoding, filtering, encoding and
remultiplexing, for segmenting and classifying audio, and for the scenes and thumbnails of a
video.

## Motivation

The goal isn't to replace `ffmpeg`, but to provide a programmatic interface for processing
audio and video files from Go. `go-media` supports all the audio and video formats FFmpeg
supports, and its bindings for libheif, LibRaw, libexif and Chromaprint are the basis for
reading HEIF/AVIF and RAW camera images, EXIF metadata, and audio fingerprints in
[go-metadata](https://github.com/mutablelogic/go-metadata). The segmenter prepares audio
for speech recognition and analysis, such as splitting a podcast into parts at its pauses
or near the times its topics change.

This module is **in development**, so its API may still change.

## Using It

```bash
go get github.com/mutablelogic/go-media
```

It needs Go 1.27 or later, and as it uses cgo, a C compiler, `pkg-config`, and **FFmpeg 8 or 9** with its
development files. Your program is linked with FFmpeg libraries dynamically, so they're also needed where it runs.

| Platform | Install |
| --- | --- |
| macOS | `brew install pkg-config ffmpeg` |
| Ubuntu 26.04 | `apt install build-essential pkg-config libavcodec-dev libavdevice-dev libavfilter-dev libavformat-dev libavutil-dev libswresample-dev libswscale-dev` |
| Fedora 44 | `dnf install gcc pkg-config ffmpeg-free-devel` |
| Arch Linux | `pacman -S gcc pkgconf ffmpeg` |

FFmpeg 8.0, which Ubuntu 26.04 has, doesn't remove the encoder's padding from the audio of Matroska files, so it can
end up to 0.2 seconds late. A graph can't use the `aselect` filter before 8.0.2, which doesn't work.

### Building the Libraries

When neither version can be installed, such as on Debian 13, `make` builds FFmpeg 8 from source, with the other
libraries which go-media has bindings for, as static libraries. The `segmenter` package needs this too, for libfvad, which
Homebrew, Debian and Fedora don't have:

```bash
git clone https://github.com/mutablelogic/go-media
make -C go-media

export PKG_CONFIG_PATH="${PWD}/go-media/build/install/lib/pkgconfig"
export CGO_LDFLAGS_ALLOW="-(W|D|l:).*" CGO_LDFLAGS="-lstdc++"
go build ./...    # In your own module
```

[Building the Libraries](docs/building.md) has what `make` needs, how to run the tests, and the Docker images and
archives of the libraries which each release has.

## Packages

The [examples](examples/README.md) are small programs, each with one job, and the place to start.

| Package | What it does |
| --- | --- |
| [reader](reader/README.md) | Opens files, URLs and [devices](docs/devices.md), and reads their streams, tags, packets and frames |
| [writer](writer/README.md) | Encodes or copies streams to files and URLs, with tags, artwork and chapters, and resamples audio |
| [frame](frame/README.md) | Pictures as Go images, samples of audio, and subtitles |
| [profile](profile/README.md) | How a stream is encoded, output formats, and lists of the codecs, formats and devices there are |
| [graph](graph/README.md) | Passes media through FFmpeg's filters, such as to scale, overlay, mix or join it |
| [segmenter](segmenter/README.md) | Cuts audio at silence or near given times, and classifies it as speech, music, silence or noise |
| [hardware](hardware/README.md) | Finds the GPUs and other devices there are, and the codecs which work with each |
| [player](player/README.md) | Plays video and audio in a window, with subtitles |
| [thumbnailer](https://pkg.go.dev/github.com/mutablelogic/go-media/thumbnailer) | Finds the scenes of a video, and its best thumbnails |

This prints the streams of a file:

```go
package main

import (
	"context"
	"fmt"
	"os"

	reader "github.com/mutablelogic/go-media/reader"
)

func main() {
	r, err := reader.Open(context.Background(), "video.mp4")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer r.Close()

	fmt.Println(r.Format().Name, r.Duration())
	for index, stream := range r.Streams() {
		fmt.Println(index, stream.Type())
	}
}
```

## Lower-Level Bindings

The packages in `sys` are bindings which follow each C library's own API closely. They're for building other
packages on, rather than for using directly: the packages above are built on `sys/ffmpeg80`, and
[go-metadata](https://github.com/mutablelogic/go-metadata) uses those for photos and audio fingerprints.

| Package | Library | For |
| --- | --- | --- |
| [sys/ffmpeg80](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/ffmpeg80) | [FFmpeg 8 and 9](https://ffmpeg.org/) | Audio and video |
| [sys/chromaprint](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/chromaprint) | [Chromaprint](https://acoustid.org/chromaprint) | Audio fingerprints |
| [sys/libexif](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/libexif) | [libexif](https://libexif.github.io/) | EXIF metadata |
| [sys/libheif](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/libheif) | [libheif](https://github.com/strukturag/libheif) | HEIF and AVIF images |
| [sys/libraw](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/libraw) | [LibRaw](https://www.libraw.org/) | RAW images from cameras |
| [sys/libfvad](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/libfvad) | [libfvad](https://github.com/dpirch/libfvad) | Detecting speech |
| [sys/libass](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/libass) | [libass](https://github.com/libass/libass) | Drawing subtitles |
| [sys/sdl3](https://pkg.go.dev/github.com/mutablelogic/go-media/sys/sdl3) | [SDL 3](https://www.libsdl.org/) | Windows, drawing video, and playing sound |

Each only needs its own library, other than Chromaprint, which needs FFmpeg too. With Homebrew's LibRaw, set
`CGO_LDFLAGS_ALLOW="-Xpreprocessor"`.

`player` needs FFmpeg, libass and SDL. `make` doesn't build SDL, so install it with `brew install sdl3`, `apt install libsdl3-dev`, `dnf install SDL3-devel` or
`pacman -S sdl3`.

## License

go-media is licensed under the [Apache License 2.0](LICENSE). Keep the copyright notice, and the
[LICENSE](LICENSE) and [NOTICE](NOTICE) files, when you distribute it.

The libraries have licenses of their own, which a program that includes them must also comply with. FFmpeg is under
the GPL as `make` builds it, and so is a program linked with that build. `make FFMPEG_LICENSE=lgpl` builds it under
the LGPL. See [Licenses](docs/licenses.md).

## Contributing

Please file bugs and feature requests as [issues](https://github.com/mutablelogic/go-media/issues). Pull requests
are welcome, after discussion of the proposed changes.
