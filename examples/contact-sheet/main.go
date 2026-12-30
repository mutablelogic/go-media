// contact-sheet makes one picture with thumbnails of a video, each with its time
// below it.
//
//	contact-sheet [-n 12] [-columns 4] [-width 320] <video> <sheet.jpg>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"log/slog"
	"os"
	"time"

	// Packages
	log "github.com/mutablelogic/go-media/log"
	thumbnailer "github.com/mutablelogic/go-media/thumbnailer"
	font "golang.org/x/image/font"
	basicfont "golang.org/x/image/font/basicfont"
	fixed "golang.org/x/image/math/fixed"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const (
	margin = 8  // Between thumbnails, in pixels
	label  = 20 // Height of the time below each
)

func run() error {
	n := flag.Int("n", 12, "number of thumbnails, at most")
	columns := flag.Int("columns", 4, "number of columns")
	width := flag.Int("width", 320, "width of each thumbnail")
	flag.Parse()
	if flag.NArg() != 2 || *n < 1 || *columns < 1 || *width < 1 {
		return errors.New("usage: contact-sheet [-n 12] [-columns 4] [-width 320] <video> <sheet.jpg>")
	}
	if err := sameFile(flag.Arg(0), flag.Arg(1)); err != nil {
		return err
	}
	t, err := thumbnailer.Open(flag.Arg(0), thumbnailer.WithSize(*width, 0))
	if err != nil {
		return err
	}
	defer t.Close()

	// There are fewer when the video is short, or its frames look alike
	thumbnails, err := t.Thumbnails(context.Background(), *n)
	if err != nil {
		return err
	}
	if len(thumbnails) == 0 {
		return errors.New("every frame is blank")
	}
	return writeJPEG(flag.Arg(1), sheet(thumbnails, min(*columns, len(thumbnails))))
}

// sheet draws thumbnails, which are all the same size, in rows
func sheet(thumbnails []thumbnailer.Thumbnail, columns int) image.Image {
	size := thumbnails[0].Image.Bounds().Size()
	cell := image.Pt(size.X+margin, size.Y+label+margin)
	rows := (len(thumbnails) + columns - 1) / columns
	img := image.NewRGBA(image.Rect(0, 0, margin+columns*cell.X, margin+rows*cell.Y))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	for i, thumbnail := range thumbnails {
		at := image.Pt(margin+i%columns*cell.X, margin+i/columns*cell.Y)
		draw.Draw(img, image.Rectangle{at, at.Add(size)}, thumbnail.Image, thumbnail.Image.Bounds().Min, draw.Src)
		text := font.Drawer{
			Dst:  img,
			Src:  image.NewUniform(color.White),
			Face: basicfont.Face7x13,
			Dot:  fixed.P(at.X, at.Y+size.Y+15),
		}
		text.DrawString(thumbnail.Time.Round(100 * time.Millisecond).String())
	}
	return img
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
