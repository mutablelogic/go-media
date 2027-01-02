// frames saves a picture of a video every few seconds, as JPEG. It seeks to
// each, so only the video around them is decoded.
//
// Pictures are as the video's stored, so one from a phone may be sideways: the
// thumbnailer package turns them upright.
//
// With -hardware, the video is decoded on a GPU or another device, when it can be.
//
//	frames [-every 5s] [-hardware] <video> <folder>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image/jpeg"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	every := flag.Duration("every", 5*time.Second, "time between pictures")
	useHardware := flag.Bool("hardware", false, "decode on a device")
	flag.Parse()
	if flag.NArg() != 2 || *every <= 0 {
		return errors.New("usage: frames [-every 5s] [-hardware] <video> <folder>")
	}
	ctx := context.Background()
	r, err := reader.Open(ctx, flag.Arg(0))
	if err != nil {
		return err
	}
	defer r.Close()

	stream, exists := r.BestStream(profile.Video)
	if !exists {
		return errors.New("there's no video")
	}
	if err := os.MkdirAll(flag.Arg(1), 0o755); err != nil {
		return err
	}
	var opts []reader.DecoderOpt
	if *useHardware {
		// It's opened once, as there's a decoder for each picture
		device, err := hardware.Default()
		if errors.Is(err, gomedia.ErrNotFound) {
			fmt.Fprintln(os.Stderr, "decoding in software:", err)
		} else if err != nil {
			return err
		} else {
			defer device.Close()
			opts = append(opts, reader.WithHardware(device))
		}
	}
	for at := time.Duration(0); at < r.Duration(); at += *every {
		path := filepath.Join(flag.Arg(1), fmt.Sprintf("frame-%08.3fs.jpg", at.Seconds()))
		if ok, err := save(ctx, r, stream, at, path, opts...); err != nil {
			return err
		} else if ok {
			fmt.Println(path)
		}
	}
	return nil
}

// save writes the first frame which is at or after a time, and returns whether
// there was one
func save(ctx context.Context, r *reader.Reader, stream int, at time.Duration, path string, opts ...reader.DecoderOpt) (bool, error) {
	// Timestamps may not start at zero. Seeking goes to the keyframe before
	// the time, as decoding starts from one
	at += r.StartTime(stream)
	if err := r.Seek(ctx, stream, at); err != nil {
		return false, err
	}

	saved := false
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		video := f.(*frame.VideoFrame)
		if t, known := video.Time(); known && t < at {
			return nil
		}
		if err := writeJPEG(video, path); err != nil {
			return err
		}
		saved = true
		return io.EOF // Stops decoding, without an error
	}, opts...)
	if err != nil {
		return false, err
	}
	if err := decoder.Add(stream); err != nil {
		return false, err
	}
	err = r.Decode(ctx, nil, decoder)
	return saved, err
}

// writeJPEG writes a frame, which may be in any of FFmpeg's pixel formats, as an
// image with square pixels
func writeJPEG(video *frame.VideoFrame, path string) error {
	img, err := video.Image(frame.WithRGB(), frame.WithSquarePixels())
	if err != nil {
		return err
	}
	w, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(jpeg.Encode(w, img, &jpeg.Options{Quality: 90}), w.Close())
}
