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
| [frames](frames/main.go) | Saves a picture every few seconds as JPEG, by seeking, and decoding on a device with `-hardware` |
| [pcm](pcm/main.go) | Decodes any audio to 16 kHz mono samples |
| [stdin](stdin/main.go) | Reads from an `io.Reader`, rather than a file |

```bash
probe etc/test/sample.mp4
artwork etc/test/sample_with_artwork.mp3 pictures
frames -every 2s etc/test/sample.mp4 pictures
pcm etc/test/sample.mp3 > audio.pcm
cat etc/test/sample.mp3 | stdin
```

## Playing

[play](play/main.go) plays a file, URL or device in a window, with the [player](../player/README.md). It needs
SDL 3, so `make examples` leaves it out. S shows the subtitles, and prints which:

```bash
go run -tags sdl ./examples/play etc/test/sample.mp4
go run -tags sdl ./examples/play -filter hflip etc/test/sample.mp4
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

## Segmenting Audio

These use the [segmenter](../segmenter/README.md):

| Example | What it does |
| --- | --- |
| [split-silence](split-silence/main.go) | Splits a recording at its silences, as WAV files |
| [split-times](split-times/main.go) | Cuts near given times, or at chapters, at the closest silence |
| [speech-chunks](speech-chunks/main.go) | Cuts a recording at its pauses into 16 kHz chunks of up to 30 seconds, for speech recognition |
| [classify](classify/main.go) | Prints when there's speech, music, silence or other sound |
| [segment-raw](segment-raw/main.go) | Segments raw samples from standard input, as they arrive |

```bash
split-silence etc/test/jfk.wav parts
split-times etc/test/jfk.wav parts 5s
speech-chunks etc/test/jfk.wav chunks
classify etc/test/jfk.wav
pcm etc/test/jfk.wav | segment-raw
```

## Scenes and Thumbnails

These use the thumbnailer:

| Example | What it does |
| --- | --- |
| [poster](poster/main.go) | Saves the picture which best represents a video |
| [contact-sheet](contact-sheet/main.go) | Makes one picture with thumbnails of a video, and their times |
| [scenes](scenes/main.go) | Prints the scenes, and their best frames' measurements, as JSON |
| [frame-at](frame-at/main.go) | Saves the picture at a time |

```bash
poster etc/test/sample.mp4 poster.jpg
contact-sheet -columns 3 etc/test/sample.mp4 sheet.jpg
scenes etc/test/sample.mp4
frame-at -width 640 etc/test/sample.mp4 2.5s picture.jpg
```

## Live Streams

| Example | What it does |
| --- | --- |
| [hls](hls/main.go) | Streams a file or camera as an HLS playlist, and deletes old segments |
| [send](send/main.go) | Plays a file at its own speed to an RTMP, SRT, UDP or TCP address |
| [receive](receive/main.go) | Records a stream from a URL, or which is sent to it |
| [live-speech](live-speech/main.go) | Prints when there's speech in a stream or from a microphone |
| [live-snapshot](live-snapshot/main.go) | Keeps a picture of a stream or camera up to date |
| [live-overlay](live-overlay/main.go) | Records a camera in the corner of a screen or stream |

```bash
hls etc/test/sample.mp4 www
receive -listen tcp://127.0.0.1:9000 received.mp4 &
send etc/test/sample.mp4 tcp://127.0.0.1:9000
live-speech -format avfoundation :0                           # macOS
live-snapshot -format v4l2 /dev/video0 picture.jpg            # Linux
live-overlay out.mp4 avfoundation 1: avfoundation 0:0         # macOS
```

- SRT needs FFmpeg built with `libsrt`
- `receive` ends when nothing arrives for `-timeout`, as UDP has no end. It carries on when a sender
  restarts
- The first Ctrl-C completes the output, and may wait for the input. A second ends the program
- `send` can't be stopped with Ctrl-C while it connects to a server which doesn't answer
- `hls` and `live-overlay` use `libx264` too

## Graphs

These use the [graph](../graph/README.md) package, as do several of the others:

| Example | What it does |
| --- | --- |
| [scale](scale/main.go) | Fits a video in a size, building the graph a node at a time |
| [picture-in-picture](picture-in-picture/main.go) | Puts one video in the corner of another |
| [watermark](watermark/main.go) | Puts a logo or text over a video |
| [burn-subtitles](burn-subtitles/main.go) | Draws subtitles on a video, from its own stream or a file |
| [concat](concat/main.go) | Joins videos of different sizes, with or without sound |
| [mix](mix/main.go) | Puts a voice over music, which is quieter while there's speech |
| [loudness](loudness/main.go) | Measures sound, and normalises it, passing it to a function |
| [waveform](waveform/main.go) | Makes a video of a waveform |
| [test-card](test-card/main.go) | Makes a test card with a beep, with no input |
| [graph-json](graph-json/main.go) | Checks and runs a graph which is stored as JSON |

```bash
scale -width 640 -height 640 etc/test/sample.mp4 square.mp4
picture-in-picture etc/test/sample.mp4 etc/test/rotated.mp4 corner.mp4
watermark -logo etc/test/sample.png etc/test/sample.mp4 logo.mp4
burn-subtitles -file subtitles.srt etc/test/sample.mp4 subtitled.mp4
concat joined.mp4 etc/test/sample.mp4 etc/test/rotated.mp4
mix etc/test/jfk.wav etc/test/sample.mp3 mixed.m4a
loudness etc/test/sample.mp3
waveform -color cyan etc/test/jfk.wav waveform.mp4
test-card -length 5s card.mp4
graph-json -check examples/graph-json/sound.json in=etc/test/jfk.wav out=louder.m4a
```

Those which write video use `libx264` too. `burn-subtitles` needs FFmpeg built with libass.

## Discovery and Devices

| Example | What it does |
| --- | --- |
| [list](list/main.go) | Lists codecs, formats, filters and devices, and their options, and the GPUs there are |
| [fingerprint](fingerprint/main.go) | Prints a recording's Chromaprint fingerprint |
| [record](record/main.go) | Records a camera and microphone until Ctrl-C |

```bash
list devices
list filters scale
list hardware
fingerprint etc/test/sample.mp3
record camera.mp4 avfoundation 0:0                    # macOS
record camera.mp4 v4l2 /dev/video0 alsa default       # Linux
```

[docs/devices.md](../docs/devices.md) describes the devices of each platform.
