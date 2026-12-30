// live-snapshot keeps a JPEG picture of a stream or camera up to date, such as for
// a web page, until the stream ends or Ctrl-C.
//
//	live-snapshot [-every 1s] udp://239.0.0.1:9000 picture.jpg
//	live-snapshot -format avfoundation 0 picture.jpg      # Camera, on macOS
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image/jpeg"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	log "github.com/mutablelogic/go-media/log"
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
	format := flag.String("format", "", "format of the input, such as avfoundation or v4l2")
	every := flag.Duration("every", time.Second, "time between pictures")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: live-snapshot [-format avfoundation] [-every 1s] <URL or device> <picture.jpg>")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	context.AfterFunc(ctx, cancel) // A second Ctrl-C ends the program

	// A sender which restarts has earlier timestamps
	r, err := reader.Open(ctx, flag.Arg(0), reader.WithInput(*format), reader.WithContinuous())
	if err != nil {
		return err
	}
	g := graph.New()
	defer g.Close()

	// Frames are left out, rather than being late, when this is too slow
	if _, err := g.AddSource("in", r, graph.WithLive()); err != nil {
		return errors.Join(err, r.Close())
	}
	var next time.Duration
	if _, err := g.AddFrameTarget("out", func(f frame.Frame) error {
		video := f.(*frame.VideoFrame)
		at, _ := video.Time()
		if at < next {
			return nil
		}
		next = at + *every
		return save(video, flag.Arg(1))
	}); err != nil {
		return err
	}
	if err := g.Parse("[in:v][out:0]"); err != nil {
		return err
	}

	if err := g.Run(ctx); err != ctx.Err() {
		return err
	}
	return nil
}

// save writes a picture, which replaces the one before it only when it's
// complete, so a program which reads it never has half of one
func save(video *frame.VideoFrame, path string) error {
	img, err := video.Image(frame.WithRGB(), frame.WithSquarePixels())
	if err != nil {
		return err
	}
	w, err := os.CreateTemp(filepath.Dir(path), ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(w.Name())
	if err := errors.Join(jpeg.Encode(w, img, nil), w.Chmod(0o644), w.Close()); err != nil {
		return err
	}
	return os.Rename(w.Name(), path)
}
