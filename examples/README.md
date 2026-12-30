# Examples

Each example is a small program, whose arguments are file names or URLs. After building the
libraries with `make`, `make examples` builds them all in `build/examples`:

```bash
make examples
build/examples/probe etc/test/sample.mp4
```

## Reading

| Example | What it does |
| --- | --- |
| [probe](probe/main.go) | Prints a file's format, duration, streams, tags and chapters |
| [artwork](artwork/main.go) | Saves the embedded cover art |
| [frames](frames/main.go) | Saves a picture every few seconds as JPEG, by seeking |
| [pcm](pcm/main.go) | Decodes any audio to 16 kHz mono samples |
| [stdin](stdin/main.go) | Reads from an `io.Reader`, rather than a file |

```bash
probe etc/test/sample.mp4
artwork etc/test/sample_with_artwork.mp3 pictures
frames -every 2s etc/test/sample.mp4 pictures
pcm etc/test/sample.mp3 > audio.pcm
cat etc/test/sample.mp3 | stdin
```

## Writing

| Example | What it does |
| --- | --- |
| [transcode](transcode/main.go) | Converts a file, with a choice of codecs, bitrate and size |
| [remux](remux/main.go) | Changes a file's container, such as MP4 to MKV, without encoding it again |
| [tag](tag/main.go) | Sets a file's tags and artwork, copying the rest, and replaces the file |
| [extract-audio](extract-audio/main.go) | Writes a video's sound as M4A, with its tags and artwork |
| [slideshow](slideshow/main.go) | Makes a video from pictures, which are Go images |
| [tone](tone/main.go) | Generates audio samples in Go, and encodes them |

```bash
transcode -width 640 etc/test/sample.mp4 small.mkv
remux etc/test/sample.mp4 sample.mkv
tag -artwork cover.jpg song.mp3 title="A Song" artist="Someone" comment=
extract-audio etc/test/sample_with_artwork.mp4 sound.m4a
slideshow -each 2s slides.mp4 etc/test/sample.jpg etc/test/sample.png
tone -hz 440 -length 5s tone.flac
```

`tag` leaves a file as it was when its format can't have a tag.

`slideshow` and `record` use `libx264`, which needs FFmpeg built with it. Otherwise, choose
another codec, such as `-codec mpeg4`.

## Discovery and Devices

| Example | What it does |
| --- | --- |
| [list](list/main.go) | Lists codecs, formats, filters and devices, and their options |
| [fingerprint](fingerprint/main.go) | Prints a recording's Chromaprint fingerprint |
| [record](record/main.go) | Records a camera and microphone until Ctrl-C |

```bash
list devices
list filters scale
fingerprint etc/test/sample.mp3
record camera.mp4 avfoundation 0:0                    # macOS
record camera.mp4 v4l2 /dev/video0 alsa default       # Linux
```

[docs/devices.md](../docs/devices.md) describes the devices of each platform.
