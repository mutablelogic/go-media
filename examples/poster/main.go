// poster saves the one picture which best represents a video, as JPEG.
//
//	poster [-width 640] <video> <picture.jpg>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"log/slog"
	"os"

	// Packages
	log "github.com/mutablelogic/go-media/log"
	thumbnailer "github.com/mutablelogic/go-media/thumbnailer"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	width := flag.Int("width", thumbnailer.DefaultWidth, "width of the picture, or 0 for the video's")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: poster [-width 640] <video> <picture.jpg>")
	}
	if err := sameFile(flag.Arg(0), flag.Arg(1)); err != nil {
		return err
	}
	t, err := thumbnailer.Open(flag.Arg(0), thumbnailer.WithSize(*width, 0))
	if err != nil {
		return err
	}
	defer t.Close()
	poster, err := t.Poster(context.Background())
	if err != nil {
		return err
	}
	fmt.Printf("%s: %.2fs, with a score of %.2f\n", flag.Arg(1), poster.Time.Seconds(), poster.Stats.Score)
	return writeJPEG(flag.Arg(1), poster.Image)
}

// sameFile returns an error when the output is the input, which it would write over
func sameFile(input, output string) error {
	in, err := os.Stat(input)
	if err != nil {
		return nil // It's a URL
	}
	if out, err := os.Stat(output); err == nil && os.SameFile(in, out) {
		return fmt.Errorf("%s is the input too", output)
	}
	return nil
}

// writeJPEG writes a picture as JPEG
func writeJPEG(path string, img image.Image) error {
	w, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(jpeg.Encode(w, img, &jpeg.Options{Quality: 90}), w.Close())
}
