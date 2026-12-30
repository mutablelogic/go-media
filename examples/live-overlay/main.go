// live-overlay records a camera in the corner of a screen or stream, with the sound
// of whichever has some, until Ctrl-C. Each input is its format and address: the
// format is "-" for a URL.
//
//	live-overlay out.mp4 avfoundation 1: avfoundation 0:0        # Screen, then camera, on macOS
//	live-overlay out.mp4 - udp://239.0.0.1:9000 v4l2 /dev/video0
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	codec := flag.String("codec", "libx264", "video codec")
	length := flag.Duration("length", 0, "how long to record, or until Ctrl-C")
	flag.Parse()
	if flag.NArg() != 5 {
		return errors.New("usage: live-overlay [-length 10s] [-codec libx264] <output.mp4> <format> <screen or stream> <format> <camera>")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	context.AfterFunc(ctx, cancel) // A second Ctrl-C ends the program

	back, err := open(ctx, flag.Arg(1), flag.Arg(2))
	if err != nil {
		return err
	}
	camera, err := open(ctx, flag.Arg(3), flag.Arg(4))
	if err != nil {
		return errors.Join(err, back.Close())
	}

	// Neither can wait for the other, so frames are left out if the graph is
	// too slow. The devices of a computer have the same clock, but a stream has
	// its own.
	opts := []graph.SourceOpt{graph.WithLive()}
	if back.IsDevice() && camera.IsDevice() {
		opts = append(opts, graph.WithSharedClock())
	}
	sound := ""
	if _, exists := camera.FirstStream(profile.Audio); exists {
		sound = "camera"
	} else if _, exists := back.FirstStream(profile.Audio); exists {
		sound = "back"
	}
	g := graph.New()
	defer g.Close()
	if _, err := g.AddSource("back", back, opts...); err != nil {
		return errors.Join(err, back.Close(), camera.Close())
	}
	if _, err := g.AddSource("camera", camera, opts...); err != nil {
		return errors.Join(err, camera.Close())
	}

	video, err := profile.NewVideoProfile(*codec)
	if err != nil {
		return err
	}
	w, err := writer.Create(ctx, flag.Arg(0), profile.OutputWithName("mp4"))
	if err != nil {
		return err
	}

	// The sound ends when the picture does
	if _, err := g.AddTarget("out", w, graph.WithProfile(video), graph.WithShortest()); err != nil {
		return errors.Join(err, w.Close())
	}

	// The camera is a quarter of the width, in the bottom right corner
	links := "[back:v]scale=1280:-2,setsar=1[screen];" +
		"[camera:v]scale=320:-2,setsar=1[corner];" +
		"[screen][corner]overlay=W-w-20:H-h-20:shortest=1,format=yuv420p[out:0]"
	if sound != "" {
		links += ";[" + sound + ":a][out:1]"
	}
	if err := g.Parse(links); err != nil {
		return err
	}

	if *length > 0 {
		ctx, cancel = context.WithTimeout(ctx, *length)
		defer cancel()
	}
	fmt.Fprintln(os.Stderr, "Recording: Ctrl-C to stop")
	if err := g.Run(ctx); err != ctx.Err() {
		return err
	}
	return nil
}

// open opens a device, or a URL when the format is "-"
func open(ctx context.Context, format, address string) (*reader.Reader, error) {
	if format == "-" {
		format = ""
	}
	r, err := reader.Open(ctx, address, reader.WithInput(format), reader.WithContinuous())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", address, err)
	}
	return r, nil
}
