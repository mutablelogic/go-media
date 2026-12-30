// frames saves a picture of a video every few seconds, as JPEG. It seeks to
// each, so only the video around them is decoded.
//
// Pictures are as the video's stored, so one from a phone may be sideways: the
// thumbnailer package turns them upright.
//
//	frames [-every 5s] <video> <folder>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image/jpeg"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

func main() {
	ff.AVUtil_log_set_level(ff.AV_LOG_ERROR)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	every := flag.Duration("every", 5*time.Second, "time between pictures")
	flag.Parse()
	if flag.NArg() != 2 || *every <= 0 {
		return errors.New("usage: frames [-every 5s] <video> <folder>")
	}
	r, err := reader.Open(flag.Arg(0))
	if err != nil {
		return err
	}
	defer r.Close()

	stream, err := firstVideo(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(flag.Arg(1), 0o755); err != nil {
		return err
	}
	for at := time.Duration(0); at < r.Duration(); at += *every {
		path := filepath.Join(flag.Arg(1), fmt.Sprintf("frame-%06.1fs.jpg", at.Seconds()))
		if ok, err := save(r, stream, at, path); err != nil {
			return err
		} else if ok {
			fmt.Println(path)
		}
	}
	return nil
}

// firstVideo returns the index of the first video stream
func firstVideo(r *reader.Reader) (int, error) {
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		if streams[index].Type() == profile.CodecType(ff.AVMEDIA_TYPE_VIDEO) {
			return index, nil
		}
	}
	return 0, errors.New("there's no video")
}

// save writes the first frame which is at or after a time, and returns whether
// there was one
func save(r *reader.Reader, stream int, at time.Duration, path string) (bool, error) {
	// Timestamps may not start at zero. Seeking goes to the keyframe before
	// the time, as decoding starts from one
	at += r.StartTime(stream)
	if err := r.Seek(stream, at); err != nil {
		return false, err
	}

	saved := false
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		video := f.(*frame.VideoFrame)
		timebase := video.TimeBase()
		if time.Duration(float64(video.BestEffortTs())*timebase.Float(int64(time.Second))) < at {
			return nil
		}
		if err := writeJPEG(video, path); err != nil {
			return err
		}
		saved = true
		return io.EOF // Stops decoding, without an error
	})
	if err != nil {
		return false, err
	}
	if err := decoder.Add(stream); err != nil {
		return false, err
	}
	err = r.Decode(context.Background(), nil, decoder)
	return saved, err
}

// writeJPEG converts a frame, which may be in any of FFmpeg's pixel formats,
// to RGB with square pixels, and writes it
func writeJPEG(video *frame.VideoFrame, path string) error {
	width, height := video.DisplaySize()
	p, err := profile.NewVideoProfile("rawvideo")
	if err != nil {
		return err
	}
	if err := errors.Join(
		p.Set(profile.OptionPixelFormat, "rgb24"),
		p.Set(profile.OptionWidth, width),
		p.Set(profile.OptionHeight, height),
	); err != nil {
		return err
	}
	resampler, err := writer.NewResampler(p.Par(), 0, ff.AVUtil_rational(1, 25))
	if err != nil {
		return err
	}
	defer resampler.Close()

	return resampler.Process(video, func(f frame.Frame) error {
		img, err := f.(*frame.VideoFrame).Image()
		if err != nil {
			return err
		}
		w, err := os.Create(path)
		if err != nil {
			return err
		}
		return errors.Join(jpeg.Encode(w, img, &jpeg.Options{Quality: 90}), w.Close())
	})
}
