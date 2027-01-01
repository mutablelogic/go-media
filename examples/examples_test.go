// Package examples_test builds each example, and runs those which don't need
// hardware, or a network other than this computer's own
package examples_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const media = "../etc/test/"

// bin is the folder which the examples are built in
var bin string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		var err error
		if bin, err = os.MkdirTemp("", "examples"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(bin)
		build := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin+string(filepath.Separator), "./...")
		if output, err := build.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n%s", err, output)
			return 1
		}
		return m.Run()
	}())
}

// command returns an example's command
func command(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return exec.CommandContext(t.Context(), filepath.Join(bin, name), args...)
}

// run runs an example, and returns its standard output
func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := command(t, name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	require.NoError(t, cmd.Run(), stderr.String())
	return stdout.String()
}

// fails runs an example which returns an error, which is what it prints
func fails(t *testing.T, name string, args ...string) error {
	t.Helper()
	var stderr bytes.Buffer
	cmd := command(t, name, args...)
	cmd.Stderr = &stderr
	require.Error(t, cmd.Run())
	return errors.New(stderr.String())
}

// video writes two seconds of video from a filter which is a source
func video(t *testing.T, path, filter string) {
	t.Helper()
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse(filter+",format=yuv420p[out:0]"))
	require.NoError(t, g.Run(t.Context()))
}

// bright returns the size of the part of a video's picture which is white, as it's
// displayed
func bright(t *testing.T, path string) (int, int) {
	t.Helper()
	picture := filepath.Join(t.TempDir(), "picture.jpg")
	run(t, "frame-at", "-width", "1024", path, "1s", picture)
	f, err := os.Open(picture)
	require.NoError(t, err)
	defer f.Close()
	img, err := jpeg.Decode(f)
	require.NoError(t, err)
	var part image.Rectangle
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if r, _, _, _ := img.At(x, y).RGBA(); r > 0x8000 {
				part = part.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return part.Dx(), part.Dy()
}

// check opens a file which an example wrote, and checks its duration, and the
// codec of each stream
func check(t *testing.T, path string, duration time.Duration, codecs ...string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })
	assert.InDelta(t, duration.Seconds(), r.Duration().Seconds(), 0.2)
	streams := r.Streams()
	require.Len(t, streams, len(codecs))
	for i, codec := range codecs {
		require.NotNil(t, streams[i].Codec())
		assert.Equal(t, codec, streams[i].Codec().Name)
	}
	return r
}

func Test_Probe(t *testing.T) {
	out := run(t, "probe", media+"sample_with_artwork.mp4")
	assert.Contains(t, out, "Duration: 5.312s")
	assert.Contains(t, out, "Stream 0: video h264 1280x720 25 fps")
	assert.Contains(t, out, "Stream 1: audio aac 48000 Hz 5.1")
	assert.Contains(t, out, "title: Sample From Big Buck Bunny")
	assert.Contains(t, out, "Artwork: image/jpeg")
	assert.Contains(t, run(t, "probe", media+"rotated.mp4"), "rotated 270 degrees")
}

func Test_Artwork(t *testing.T) {
	dir := t.TempDir()
	run(t, "artwork", media+"sample_with_artwork.mp3", dir)
	size(t, filepath.Join(dir, "artwork-1.jpeg"), 640, 360)
	assert.Error(t, command(t, "artwork", media+"sample.mp3", dir).Run())
}

func Test_Frames(t *testing.T) {
	dir := t.TempDir()
	run(t, "frames", "-every", "2s", media+"sample.mp4", dir)
	for _, at := range []string{"0000.000", "0002.000", "0004.000"} {
		size(t, filepath.Join(dir, "frame-"+at+"s.jpg"), 1280, 720)
	}

	// Each has a name of its own
	dir = t.TempDir()
	run(t, "frames", "-every", "50ms", media+"rotated.mp4", dir)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, files, 40)

	// On a device
	if device, err := hardware.Default(); err == nil {
		device.Close()
		dir = t.TempDir()
		run(t, "frames", "-every", "2s", "-hardware", media+"sample.mp4", dir)
		size(t, filepath.Join(dir, "frame-0004.000s.jpg"), 1280, 720)
	}
}

// size checks the size of a JPEG
func size(t *testing.T, path string, width, height int) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	img, err := jpeg.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	assert.Equal(t, width, img.Bounds().Dx())
	assert.Equal(t, height, img.Bounds().Dy())
}

func Test_PCM(t *testing.T) {
	// Eleven seconds of 16-bit samples, which are the file's own
	out := run(t, "pcm", media+"jfk.wav")
	wav, err := os.ReadFile(media + "jfk.wav")
	require.NoError(t, err)
	assert.Len(t, out, 11*16000*2)
	assert.True(t, bytes.HasSuffix(wav, []byte(out)))

	// Resampled from 44.1 kHz stereo
	assert.InDelta(t, 20.73*16000*2, len(run(t, "pcm", media+"sample.mp3")), 3200)
}

func Test_Stdin(t *testing.T) {
	data, err := os.ReadFile(media + "sample.mp3")
	require.NoError(t, err)
	cmd := command(t, "stdin")
	cmd.Stdin = bytes.NewReader(data) // Through a pipe, which can't seek
	out, err := cmd.Output()
	require.NoError(t, err)
	assert.Contains(t, string(out), "Format: mp3")
	assert.Contains(t, string(out), "Stream 0: audio, 795 packets")
}

func Test_Transcode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "small.mkv")
	out := run(t, "transcode", "-video", "mpeg4", "-bitrate", "500000", "-width", "320", "-audio", "aac", media+"sample.mp4", path)
	assert.Contains(t, out, "mpeg4 320x180")
	check(t, path, 5312*time.Millisecond, "mpeg4", "aac")

	path = filepath.Join(dir, "sound.flac")
	run(t, "transcode", "-video", "none", media+"sample.mp4", path)
	check(t, path, 5312*time.Millisecond, "flac")
	assert.Error(t, command(t, "transcode", media+"sample.mp4", filepath.Join(dir, "nothing")).Run())
}

func Test_Remux(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.mkv", "a.ts", "a.mov"} {
		path := filepath.Join(dir, name)
		assert.Empty(t, run(t, "remux", media+"sample.mp4", path))
		check(t, path, 5312*time.Millisecond, "h264", "aac")
	}

	// A stream which the format can't have is left out
	path := filepath.Join(dir, "a.m4a")
	run(t, "remux", media+"sample.mp3", filepath.Join(dir, "a.mkv"))
	assert.Contains(t, run(t, "remux", media+"sample.mp4", filepath.Join(dir, "a.aac")), "Stream 0 is left out")
	run(t, "extract-audio", media+"sample.mp4", path)
	assert.Error(t, command(t, "remux", path, filepath.Join(dir, "a.webm")).Run())

	// Artwork is kept, when the format can have it
	for _, name := range []string{"artwork.mp4", "artwork.mkv"} {
		path = filepath.Join(dir, name)
		assert.Empty(t, run(t, "remux", media+"sample_with_artwork.mp4", path))
		assert.Len(t, check(t, path, 5312*time.Millisecond, "h264", "aac").Metadata(gomedia.MetaArtwork), 1)
	}
	assert.Contains(t, run(t, "remux", media+"sample_with_artwork.mp4", filepath.Join(dir, "artwork.mov")), "Artwork is left out")
}

// A file isn't written over itself
func Test_SameFile(t *testing.T) {
	data, err := os.ReadFile(media + "sample.mp4")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "a.mp4")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	for _, name := range []string{"remux", "transcode", "extract-audio", "poster", "contact-sheet", "frame-at"} {
		args := []string{path, path}
		if name == "frame-at" {
			args = []string{path, "1s", path}
		}
		assert.Error(t, command(t, name, args...).Run(), name)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(data, after), name)
	}

	// Nor one which is given as a URL, for either
	url := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
	stored := filepath.Join(t.TempDir(), "graph.json")
	require.NoError(t, os.WriteFile(stored, []byte(`{"nodes":[{"type":"source","name":"in"},{"type":"target","name":"out"}],"links":[{"from":"in:v","to":"out:0"}]}`), 0o600))
	for _, args := range [][]string{
		{"remux", url, path}, {"transcode", path, url}, {"scale", "-codec", "mpeg4", url, path}, {"scale", "-codec", "mpeg4", path, url},
		{"concat", "-codec", "mpeg4", path, media + "rotated.mp4", url}, {"watermark", "-codec", "mpeg4", "-logo", media + "sample.png", url, path},
		{"picture-in-picture", "-codec", "mpeg4", media + "rotated.mp4", url, path}, {"mix", url, path, path}, {"waveform", "-codec", "mpeg4", url, path},
		{"graph-json", stored, "in=" + path, "out=" + path}, {"graph-json", stored, "in=" + url, "out=" + path},
	} {
		assert.ErrorContains(t, fails(t, args[0], args[1:]...), "is the input too", "%v", args)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(data, after), "%v", args)
	}

	// Nor one of the files which are written to a folder
	data, err = os.ReadFile(media + "jfk.wav")
	require.NoError(t, err)
	for name, file := range map[string]string{"split-times": "part-001.wav", "split-silence": "part-001.wav", "speech-chunks": "chunk-001.wav"} {
		dir := t.TempDir()
		path := filepath.Join(dir, file)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		args := []string{path, dir}
		if name == "split-times" {
			args = append(args, "5s")
		}
		assert.Error(t, command(t, name, args...).Run(), name)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.True(t, bytes.Equal(data, after), name)
	}
}

// writeAudio writes mono 16 kHz samples as a WAV file, with any metadata
func writeAudio(t *testing.T, path string, samples []float32, meta ...gomedia.Metadata) {
	t.Helper()
	p, err := profile.NewAudioProfile("pcm_s16le")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionSampleRate, 16000))
	require.NoError(t, p.Set(profile.OptionSampleFormat, "s16"))
	require.NoError(t, p.Set(profile.OptionChannelLayout, "mono"))
	f, err := frame.NewAudioFrame(0)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, f.FromFloat32(samples, 16000, 1))
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithProfile(0, p), writer.WithMetadata(meta...))
	require.NoError(t, err)
	require.NoError(t, w.Encode(f))
	require.NoError(t, w.Close())
}

// tone returns samples of a sound, from a time to another
func tone(from, to, level float64) []float32 {
	samples := make([]float32, int((to-from)*16000))
	for i := range samples {
		samples[i] = float32(level * math.Sin(2*math.Pi*440*float64(i)/16000))
	}
	return samples
}

func Test_Tag(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"sample_with_artwork.mp3", "sample_with_artwork.mp4", "sample.ogg"} {
		path := filepath.Join(dir, name)
		if name == "sample.ogg" {
			run(t, "transcode", "-audio", "flac", media+"sample.mp3", path)
			run(t, "tag", "-artwork", media+"sample.jpg", path)
		} else {
			data, err := os.ReadFile(media + name)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, data, 0o600))
		}
		before := open(t, path)
		streams, artwork := len(before.Streams()), before.Metadata(gomedia.MetaArtwork)[0].Bytes()
		require.NoError(t, before.Close())

		// Set, then removed, with the artwork kept
		run(t, "tag", path, "title=A Title", "artist=Someone")
		after := open(t, path)
		assert.Equal(t, "A Title", after.Metadata("title")[0].Value())
		assert.Equal(t, "Someone", after.Metadata("artist")[0].Value())
		assert.Equal(t, artwork, after.Metadata(gomedia.MetaArtwork)[0].Bytes())
		assert.Len(t, after.Streams(), streams)
		require.NoError(t, after.Close())
		run(t, "tag", "-artwork", media+"sample.png", path, "artist=")
		after = open(t, path)
		assert.Equal(t, "A Title", after.Metadata("title")[0].Value())
		assert.Empty(t, after.Metadata("artist"))
		assert.Equal(t, "image/png", after.Metadata(gomedia.MetaArtwork)[0].Value())
		require.NoError(t, after.Close())
	}

	// A tag which the format can't have leaves the file as it was
	path := filepath.Join(dir, "sample_with_artwork.mp4")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Error(t, command(t, "tag", path, "nothing=1").Run())
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, after))

	// Nor is there anything else in the folder
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, files, 3)
}

// open opens a file, which the test closes, as Windows doesn't replace one
// which is open
func open(t *testing.T, path string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	return r
}

func Test_ExtractAudio(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sound.m4a")
	run(t, "extract-audio", media+"sample_with_artwork.mp4", path)
	r := check(t, path, 5312*time.Millisecond, "aac")
	title := r.Metadata("title")
	require.Len(t, title, 1)
	assert.Equal(t, "Sample From Big Buck Bunny", title[0].Value())
	assert.Len(t, r.Metadata(gomedia.MetaArtwork), 1)
}

func Test_Slideshow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slides.mp4")
	run(t, "slideshow", "-codec", "mpeg4", "-each", "1s", path, media+"sample.jpg", media+"sample.png")
	check(t, path, 2*time.Second, "mpeg4")
}

func Test_Tone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tone.flac")
	run(t, "tone", "-length", "1500ms", path)
	title := check(t, path, 1500*time.Millisecond, "flac").Metadata("title")
	require.Len(t, title, 1)
	assert.Equal(t, "440 Hz tone", title[0].Value())
}

func Test_Scale(t *testing.T) {
	path := filepath.Join(t.TempDir(), "square.mp4")
	out := run(t, "scale", "-codec", "mpeg4", "-width", "320", "-height", "320", media+"sample.mp4", path)
	assert.Contains(t, out, "out:0: mpeg4 320x320 yuv420p at 25/1 fps\n")
	assert.Contains(t, out, "out:1: aac 48000 Hz 5.1\n")
	r := check(t, path, 5312*time.Millisecond, "mpeg4", "aac")
	assert.Equal(t, 320, r.Streams()[0].Par().Height())
}

func Test_Loudness(t *testing.T) {
	var before, after float64
	out := run(t, "loudness", "-target", "-20", media+"sample.mp3")
	_, err := fmt.Sscanf(out, "%f LUFS, and %f LUFS once it's normalised", &before, &after)
	require.NoError(t, err, out)
	assert.InDelta(t, -11.6, before, 0.5)
	assert.InDelta(t, -20, after, 1)
}

// The video which is written has the length and sound of the main one
func Test_PictureInPicture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corner.mp4")
	run(t, "picture-in-picture", "-codec", "mpeg4", media+"sample.mp4", media+"rotated.mp4", path)
	check(t, path, 5312*time.Millisecond, "mpeg4", "aac")

	// It's red and blue, until it ends after two seconds
	corner := func(at string) color.NRGBA {
		picture := filepath.Join(t.TempDir(), "corner.jpg")
		run(t, "frame-at", "-width", "1280", path, at, picture)
		f, err := os.Open(picture)
		require.NoError(t, err)
		defer f.Close()
		img, err := jpeg.Decode(f)
		require.NoError(t, err)
		return color.NRGBAModel.Convert(img.At(1000, 600)).(color.NRGBA)
	}
	c := corner("1s")
	assert.Greater(t, c.R, uint8(200))
	assert.Less(t, c.G, uint8(60))
	assert.Greater(t, corner("4s").G, uint8(60))

	// Neither is squashed when its pixels aren't square: both are 16:9
	dir := t.TempDir()
	screen, small := filepath.Join(dir, "screen.mkv"), filepath.Join(dir, "small.mkv")
	video(t, screen, "color=black:size=720x576:duration=2,setsar=64/45")
	video(t, small, "color=white:size=720x576:duration=2,setsar=64/45")
	run(t, "picture-in-picture", "-codec", "mpeg4", screen, small, path)
	r := check(t, path, 2*time.Second, "mpeg4")
	assert.Equal(t, 1024, r.Streams()[0].Par().Width())
	assert.Equal(t, 576, r.Streams()[0].Par().Height())
	width, height := bright(t, path)
	assert.InDelta(t, 256+4, width, 4)
	assert.InDelta(t, 144+4, height, 4)
}

func Test_Watermark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logo.mp4")
	run(t, "watermark", "-codec", "mpeg4", "-logo", media+"sample.png", media+"rotated.mp4", path)
	check(t, path, 2*time.Second, "mpeg4")
	assert.Error(t, command(t, "watermark", media+"rotated.mp4", path).Run())

	// A square logo is square, on video whose pixels aren't
	dir := t.TempDir()
	in, logo := filepath.Join(dir, "in.mkv"), filepath.Join(dir, "logo.mkv")
	video(t, in, "color=black:size=720x576:duration=2,setsar=64/45")
	video(t, logo, "color=white:size=100x100:duration=2")
	run(t, "watermark", "-codec", "mpeg4", "-opacity", "1", "-logo", logo, in, path)
	width, height := bright(t, path)
	assert.InDelta(t, 1024/6, width, 4)
	assert.InDelta(t, width, height, 4)
}

// subtitled copies a video, with a subtitle at half a second, and times from a start
func subtitled(t *testing.T, from, to string, start time.Duration) {
	t.Helper()
	r, err := reader.Open(t.Context(), from)
	require.NoError(t, err)
	defer r.Close()
	p, err := profile.NewSubtitleProfile("srt")
	require.NoError(t, err)
	w, err := writer.Create(t.Context(), to, profile.OutputWithName("matroska"), writer.WithProfile(0, r.Streams()[0]), writer.WithProfile(1, p))
	require.NoError(t, err)
	sub := ff.NewSubtitle((start + 500*time.Millisecond).Microseconds())
	require.NoError(t, sub.SetText("Hello", 0, 1000))
	f := frame.NewSubtitleFrame(1, sub)
	defer f.Close()
	require.NoError(t, w.Encode(f))
	shift := int64(start.Seconds() / r.Streams()[0].TimeBase().Float(1))
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		p.SetPts(p.Pts() + shift)
		p.SetDts(p.Dts() + shift)
		return w.WritePacket(p)
	}, nil))
	require.NoError(t, w.Close())
	check, err := reader.Open(t.Context(), to)
	require.NoError(t, err)
	defer check.Close()
	require.Equal(t, start, check.StartTime(0))
}

// Subtitles are drawn at their times, from a file, whose name FFmpeg's syntax would need to
// escape, and from the video's own stream
func Test_BurnSubtitles(t *testing.T) {
	if _, err := graph.Filter("subtitles"); err != nil {
		t.Skip("FFmpeg isn't built with libass")
	}
	dir := t.TempDir()
	in, out, text := filepath.Join(dir, "in.mkv"), filepath.Join(dir, "out.mkv"), filepath.Join(dir, "it's [a], text.srt")
	video(t, in, "color=black:size=1024x576:duration=2")
	for at, shown := range map[string]bool{"00:00:00,500 --> 00:00:01,500": true, "00:00:01,500 --> 00:00:01,900": false} {
		require.NoError(t, os.WriteFile(text, []byte("1\n"+at+"\nHello\n"), 0o644))
		run(t, "burn-subtitles", "-codec", "mpeg4", "-file", text, in, out)
		check(t, out, 2*time.Second, "mpeg4")
		width, height := bright(t, out)
		assert.Equal(t, shown, width > 50 && height > 15, "%s: %dx%d", at, width, height)
	}
	assert.Error(t, command(t, "burn-subtitles", "-codec", "mpeg4", in, out).Run(), "it has no subtitles")

	// The video's own, whose times start at zero, or not
	for _, start := range []time.Duration{0, 10 * time.Second} {
		own := filepath.Join(dir, "own.mkv")
		subtitled(t, in, own, start)
		run(t, "burn-subtitles", "-codec", "mpeg4", own, out)
		width, height := bright(t, out)
		assert.True(t, width > 50 && height > 15, "%v: %dx%d", start, width, height)
	}
}

func Test_TestCard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "card.mp4")
	assert.ErrorContains(t, fails(t, "test-card", "-codec", "mpeg4", "-length", "0", path), "usage")
	run(t, "test-card", "-codec", "mpeg4", "-length", "2s", path)
	check(t, path, 2*time.Second, "mpeg4", "aac")
}

func Test_Mix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mix.flac")
	run(t, "mix", media+"jfk.wav", media+"sample.mp3", path)
	check(t, path, 11*time.Second, "flac")

	// The voice is longer
	run(t, "mix", media+"sample.mp3", media+"jfk.wav", path)
	check(t, path, 20734*time.Millisecond, "flac")
}

// One has no sound, and another size
func Test_Concat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "joined.mp4")
	run(t, "concat", "-codec", "mpeg4", "-width", "320", "-height", "180", path, media+"sample.mp4", media+"rotated.mp4")
	check(t, path, 7312*time.Millisecond, "mpeg4", "aac")
	assert.Error(t, command(t, "concat", path, media+"jfk.wav").Run())

	// Silence for a picture, which has no length, would never end
	assert.ErrorContains(t, fails(t, "concat", "-codec", "mpeg4", path, media+"sample.png"), "length isn't known")
}

func Test_Waveform(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wave.mp4")
	run(t, "waveform", "-codec", "mpeg4", "-color", "0x33ccff", media+"jfk.wav", path)
	check(t, path, 11*time.Second, "mpeg4", "aac")
}

func Test_GraphJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sound.flac")
	args := []string{"graph-json/sound.json", "in=" + media + "jfk.wav", "out=" + path}
	var validation schema.Validation
	require.NoError(t, json.Unmarshal([]byte(run(t, "graph-json", append([]string{"-check"}, args...)...)), &validation))
	require.Len(t, validation.Profiles, 1)
	assert.Equal(t, 44100, validation.Profiles[0].Format.SampleRate)
	assert.NoFileExists(t, path)
	run(t, "graph-json", args...)
	check(t, path, 11*time.Second, "flac")
	assert.Error(t, command(t, "graph-json", args[0], args[1]).Run())

	// A node which isn't there
	stored := filepath.Join(t.TempDir(), "graph.json")
	require.NoError(t, os.WriteFile(stored, []byte(`{"nodes":[null]}`), 0o600))
	assert.ErrorContains(t, fails(t, "graph-json", "-check", stored), "a node is nil")
}

func Test_List(t *testing.T) {
	assert.Contains(t, run(t, "list", "codecs"), "mpeg4")
	assert.Contains(t, run(t, "list", "formats"), "matroska")
	assert.Contains(t, run(t, "list", "filters"), "scale")
	run(t, "list", "devices")
	run(t, "list", "hardware")
	for _, args := range [][]string{{"codecs", "aac"}, {"formats", "mp4"}, {"filters", "scale"}} {
		var got struct {
			Name string `json:"name"`
		}
		require.NoError(t, json.Unmarshal([]byte(run(t, "list", args...)), &got))
		assert.Equal(t, args[1], got.Name)
	}
	assert.Error(t, command(t, "list", "nothing").Run())
}

func Test_Fingerprint(t *testing.T) {
	out := run(t, "fingerprint", media+"sample.mp3")
	assert.Contains(t, out, "DURATION=20\n")
	assert.Regexp(t, `FINGERPRINT=AQAA[\w-]{100,}\n$`, out)
}

// FFmpeg's test sources are in place of a camera and microphone
func Test_Record(t *testing.T) {
	path := filepath.Join(t.TempDir(), "camera.mp4")
	run(t, "record", "-codec", "mpeg4", "-length", "2s", path, "lavfi", "testsrc2,realtime", "lavfi", "sine,arealtime")
	r := check(t, path, 2*time.Second, "mpeg4", "aac")
	assert.Greater(t, r.Duration(), time.Second)
}

// A file is sent to the receiver, which copies the same streams
func Test_SendReceive(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := "tcp://" + listener.Addr().String()
	require.NoError(t, listener.Close())

	path := filepath.Join(t.TempDir(), "received.mp4")
	receive := command(t, "receive", "-listen", address, path)
	require.NoError(t, receive.Start())
	for i := 0; command(t, "send", media+"sample.mp4", address).Run() != nil; i++ {
		require.Less(t, i, 100)
		time.Sleep(100 * time.Millisecond) // Until it's listening
	}
	require.NoError(t, receive.Wait())
	check(t, path, 5300*time.Millisecond, "h264", "aac")
}

// Without a sender, UDP has no end, or an error
func Test_Receive_timeout(t *testing.T) {
	t.Parallel()
	start := time.Now()
	assert.Error(t, command(t, "receive", "-timeout", "500ms", "udp://127.0.0.1:0", filepath.Join(t.TempDir(), "a.ts")).Run())
	assert.Less(t, time.Since(start), 20*time.Second)
}

func Test_HLS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run(t, "hls", "-codec", "mpeg4", media+"sample.mp4", dir)
	playlist, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
	require.NoError(t, err)
	assert.Equal(t, 3, strings.Count(string(playlist), "#EXTINF"), string(playlist))
	assert.Contains(t, string(playlist), "#EXT-X-ENDLIST")
	check(t, filepath.Join(dir, "index0.ts"), 2*time.Second, "mpeg4", "aac")

	// A file whose duration isn't known isn't live, so it's read at its own speed
	raw := filepath.Join(t.TempDir(), "sample.h264")
	run(t, "remux", media+"sample.mp4", raw)
	r := open(t, raw)
	assert.Zero(t, r.Duration())
	require.NoError(t, r.Close())
	start := time.Now()
	run(t, "hls", "-codec", "mpeg4", raw, t.TempDir())
	assert.Greater(t, time.Since(start), 4*time.Second)
}

// restarted returns the path of an MPEG-TS stream whose sender restarted, so its
// timestamps go back to the start
func restarted(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, "remux", media+"sample.mp4", filepath.Join(dir, "a.ts"))
	data, err := os.ReadFile(filepath.Join(dir, "a.ts"))
	require.NoError(t, err)
	path := filepath.Join(dir, "b.ts")
	require.NoError(t, os.WriteFile(path, append(slices.Clone(data), data...), 0o600))
	return path
}

func Test_Receive_restart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a.mp4")
	run(t, "receive", restarted(t), path)
	check(t, path, 10600*time.Millisecond, "h264", "aac")
}

// When a sender goes quiet, the first Ctrl-C waits for it, and the second ends the
// program
func Test_LiveSnapshot_interrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a program can't be sent an interrupt")
	}
	t.Parallel()
	data, err := os.ReadFile(restarted(t))
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		if conn, err := listener.Accept(); err == nil {
			defer conn.Close()
			_, _ = conn.Write(data)
			<-t.Context().Done()
		}
	}()
	path := filepath.Join(t.TempDir(), "picture.jpg")
	cmd := command(t, "live-snapshot", "tcp://"+listener.Addr().String(), path)
	require.NoError(t, cmd.Start())
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	require.Eventually(t, func() bool { _, err := os.Stat(path); return err == nil }, 20*time.Second, 50*time.Millisecond)
	time.Sleep(3 * time.Second) // Until it has read everything
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	time.Sleep(500 * time.Millisecond)
	_ = cmd.Process.Signal(os.Interrupt)
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Error("it's still running")
	}
}

func Test_LiveSpeech(t *testing.T) {
	assert.Regexp(t, `^0\.00s to \d+\.\d\ds\n`, run(t, "live-speech", media+"jfk.wav"))
}

func Test_LiveSnapshot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "picture.jpg")
	run(t, "live-snapshot", "-format", "lavfi", "testsrc2=s=320x240:d=2,realtime", path)
	size(t, path, 320, 240)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, files, 1)
}

func Test_LiveOverlay(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "overlay.mp4")
	run(t, "live-overlay", "-codec", "mpeg4", "-length", "2s", path,
		"lavfi", "testsrc2=s=1280x720,realtime", "lavfi", "smptebars=s=640x480,realtime[out0];sine,arealtime[out1]")
	r := open(t, path)
	defer r.Close()
	assert.Len(t, r.Streams(), 2)
	assert.Greater(t, r.Duration(), time.Second)

	// It ends when the picture behind does, although the camera's sound doesn't
	path = filepath.Join(t.TempDir(), "short.mp4")
	run(t, "live-overlay", "-codec", "mpeg4", "-length", "20s", path,
		"lavfi", "testsrc2=s=1280x720:d=1,realtime", "lavfi", "smptebars=s=640x480,realtime[out0];sine,arealtime[out1]")
	short := open(t, path)
	defer short.Close()
	assert.Less(t, short.Duration(), 3*time.Second)
}

func Test_SplitSilence(t *testing.T) {
	dir := t.TempDir()
	assert.Contains(t, run(t, "split-silence", media+"jfk.wav", dir), "0.00s to 2.30s")
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, files, 3)
	check(t, filepath.Join(dir, "part-001.wav"), 2300*time.Millisecond, "pcm_s16le")

	// Short sounds aren't silence, although the average of each part is
	var samples []float32
	for range 8 {
		samples = append(samples, tone(0, 0.02, 0.05)...)
		samples = append(samples, tone(0, 0.48, 0)...)
	}
	path := filepath.Join(dir, "taps.mka")
	writeAudio(t, path, samples)
	assert.Contains(t, run(t, "split-silence", path, t.TempDir()), "part-001.wav")

	// A quiet hum is, although its peaks are over the threshold
	writeAudio(t, path, tone(0, 4, 0.012))
	assert.Empty(t, run(t, "split-silence", path, t.TempDir()))
}

func Test_SpeechChunks(t *testing.T) {
	dir := t.TempDir()
	assert.Contains(t, run(t, "speech-chunks", media+"jfk.wav", dir), "chunk-003.wav")
	check(t, filepath.Join(dir, "chunk-001.wav"), 5*time.Second, "pcm_s16le")

	// All of the speech, when it's quiet, or tones follow it
	pcm := []byte(run(t, "pcm", media+"jfk.wav"))
	speech := make([]float32, len(pcm)/2)
	for i := range speech {
		speech[i] = float32(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
	}
	quiet := make([]float32, len(speech))
	for i := range speech {
		quiet[i] = speech[i] / 16 // 24 dB
	}
	path := filepath.Join(dir, "speech.mka")
	writeAudio(t, path, quiet)
	assert.Greater(t, written(t, run(t, "speech-chunks", path, t.TempDir())), 9.0)
	writeAudio(t, path, append(slices.Clone(speech[:2*16000]), tone(0, 8, 0.3)...))
	assert.Greater(t, written(t, run(t, "speech-chunks", path, t.TempDir())), 1.5)
}

// written returns the total length, in seconds, of the parts which an example
// printed, such as "part-001.wav: 0.00s to 2.30s"
func written(t *testing.T, output string) float64 {
	t.Helper()
	var total float64
	for _, match := range regexp.MustCompile(`(\d+\.\d\d)s to (\d+\.\d\d)s`).FindAllStringSubmatch(output, -1) {
		from, err := strconv.ParseFloat(match[1], 64)
		require.NoError(t, err)
		to, err := strconv.ParseFloat(match[2], 64)
		require.NoError(t, err)
		total += to - from
	}
	return total
}

func Test_SplitTimes(t *testing.T) {
	dir := t.TempDir()
	run(t, "split-times", media+"jfk.wav", dir, "5s")
	first := open(t, filepath.Join(dir, "part-001.wav"))
	defer first.Close()
	second := open(t, filepath.Join(dir, "part-002.wav"))
	defer second.Close()
	assert.InDelta(t, 5, first.Duration().Seconds(), 1)
	assert.InDelta(t, 11, (first.Duration() + second.Duration()).Seconds(), 0.05)

	// It has no chapters
	assert.Error(t, command(t, "split-times", media+"jfk.wav", dir).Run())

	// A chapter which is too short is joined to the one before it
	path := filepath.Join(dir, "chapters.mka")
	writeAudio(t, path, tone(0, 9, 0.3),
		gomedia.NewMetadata(gomedia.MetaChapter, gomedia.Chapter{End: 4 * time.Second}),
		gomedia.NewMetadata(gomedia.MetaChapter, gomedia.Chapter{Start: 4 * time.Second, End: 5500 * time.Millisecond}),
		gomedia.NewMetadata(gomedia.MetaChapter, gomedia.Chapter{Start: 5500 * time.Millisecond, End: 9 * time.Second}))
	parts := run(t, "split-times", path, t.TempDir())
	assert.Equal(t, 2, strings.Count(parts, "\n"), parts)
}

func Test_Classify(t *testing.T) {
	assert.Regexp(t, `0\.00s to +\d\.\d\ds  speech\n.*  silence\n`, run(t, "classify", media+"jfk.wav"))
}

func Test_SegmentRaw(t *testing.T) {
	cmd := command(t, "segment-raw")
	cmd.Stdin = bytes.NewReader([]byte(run(t, "pcm", media+"jfk.wav")))
	out, err := cmd.Output()
	require.NoError(t, err)
	assert.Regexp(t, `^ +0\.00s +\d\.\d\ds  speech +peak 0\.\d\d\n`, string(out))
}

func Test_Poster(t *testing.T) {
	path := filepath.Join(t.TempDir(), "poster.jpg")
	run(t, "poster", "-width", "320", media+"sample.mp4", path)
	size(t, path, 320, 180)
}

func Test_FrameAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "frame.jpg")
	run(t, "frame-at", media+"sample.mp4", "2.5s", path)
	size(t, path, 1280, 720)
	assert.Error(t, command(t, "frame-at", media+"sample.mp4", "1h", path).Run())
}

func Test_Scenes(t *testing.T) {
	var scenes []struct {
		Duration   float64 `json:"duration"`
		Transition string  `json:"transition"`
		Best       struct {
			Score float64 `json:"score"`
		} `json:"best"`
	}
	require.NoError(t, json.Unmarshal([]byte(run(t, "scenes", media+"sample.mp4")), &scenes))
	require.Len(t, scenes, 1)
	assert.Equal(t, "start", scenes[0].Transition)
	assert.Greater(t, scenes[0].Best.Score, 0.0)
}

func Test_ContactSheet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sheet.jpg")
	run(t, "contact-sheet", "-n", "4", "-columns", "2", "-width", "160", media+"sample.mp4", path)
	size(t, path, 8+2*(160+8), 8+2*(90+20+8))
}

// It needs SDL, so it's only built when that's installed
func Test_play(t *testing.T) {
	if err := exec.Command("pkg-config", "--exists", "sdl3").Run(); err != nil {
		t.Skip("SDL 3 isn't installed")
	}
	if output, err := exec.Command("go", "build", "-tags=sdl", "-ldflags=-s -w", "-o", bin+string(filepath.Separator), "./play").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	t.Setenv("SDL_VIDEO_DRIVER", "dummy")
	t.Setenv("SDL_AUDIO_DRIVER", "dummy")
	t.Setenv("SDL_RENDER_DRIVER", "software")
	start := time.Now()
	run(t, "play", "-volume", "0.5", media+"rotated.mp4")
	run(t, "play", "-filter", "hflip", media+"sample.mp4")
	assert.Greater(t, time.Since(start), 5*time.Second)
	assert.ErrorContains(t, fails(t, "play", "-volume", "2", media+"rotated.mp4"), "volume")
}
