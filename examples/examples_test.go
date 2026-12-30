// Package examples_test builds each example, and runs those which don't need
// hardware or a network
package examples_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	reader "github.com/mutablelogic/go-media/reader"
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

// check opens a file which an example wrote, and checks its duration, and the
// codec of each stream
func check(t *testing.T, path string, duration time.Duration, codecs ...string) *reader.Reader {
	t.Helper()
	r, err := reader.Open(path)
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
	for _, at := range []string{"0000.0", "0002.0", "0004.0"} {
		size(t, filepath.Join(dir, "frame-"+at+"s.jpg"), 1280, 720)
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

func Test_List(t *testing.T) {
	assert.Contains(t, run(t, "list", "codecs"), "mpeg4")
	assert.Contains(t, run(t, "list", "formats"), "matroska")
	assert.Contains(t, run(t, "list", "filters"), "scale")
	run(t, "list", "devices")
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
