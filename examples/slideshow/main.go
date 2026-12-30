// slideshow makes an MP4 video from pictures, each fitted to the video's size.
//
//	slideshow [-each 3s] [-codec libx264] <output.mp4> <picture>...
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"os"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	writer "github.com/mutablelogic/go-media/writer"
	draw "golang.org/x/image/draw"
)

const (
	width, height = 1280, 720
	frameRate     = 25
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (result error) {
	each := flag.Duration("each", 3*time.Second, "time each picture is shown")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() < 2 {
		return errors.New("usage: slideshow [-each 3s] [-codec libx264] <output.mp4> <picture>...")
	}

	p, err := profile.NewVideoProfile(*codec)
	if err != nil {
		return err
	}
	if err := errors.Join(
		p.Set(profile.OptionWidth, width),
		p.Set(profile.OptionHeight, height),
		p.Set(profile.OptionFrameRate, frameRate),
		p.Set(profile.OptionPixelFormat, "yuv420p"),

		// HD video's colors, which players otherwise have to guess
		p.Set(profile.OptionColorSpace, "bt709"),
		p.Set(profile.OptionColorPrimaries, "bt709"),
		p.Set(profile.OptionColorTransfer, "bt709"),
		p.Set(profile.OptionColorRange, "tv"),
	); err != nil {
		return err
	}
	// The index is at the start, so a browser plays it as it downloads
	output := profile.OutputWithName("mp4")
	if err := output.Set("movflags", "faststart"); err != nil {
		return err
	}
	ctx := context.Background()
	w, err := writer.Create(ctx, flag.Arg(0), output, writer.WithProfile(0, p))
	if err != nil {
		return err
	}
	// Closing writes the frames which the encoder still has, and the index
	defer func() { result = errors.Join(result, w.Close()) }()

	video, err := frame.NewVideoFrame(0)
	if err != nil {
		return err
	}
	defer video.Close()
	for _, path := range flag.Args()[1:] {
		slide, err := load(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := video.FromImage(slide); err != nil {
			return err
		}
		// The writer converts the frame from RGBA, and gives each the next
		// timestamp at the frame rate
		for range int(each.Seconds() * frameRate) {
			if err := w.Encode(video); err != nil {
				return err
			}
		}
	}
	return nil
}

// load returns a picture in the middle of a black one of the video's size
func load(path string) (*image.RGBA, error) {
	r, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	src, _, err := image.Decode(r)
	if err != nil {
		return nil, err
	}

	size := src.Bounds().Size()
	scale := min(float64(width)/float64(size.X), float64(height)/float64(size.Y))
	w, h := int(float64(size.X)*scale), int(float64(size.Y)*scale)
	x, y := (width-w)/2, (height-h)/2

	slide := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(slide, slide.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(slide, image.Rect(x, y, x+w, y+h), src, src.Bounds(), draw.Over, nil)
	return slide, nil
}
