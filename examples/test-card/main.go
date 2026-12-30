// test-card makes a video of a test card, with a beep each second, from filters
// which are sources, so there's no input.
//
//	test-card [-length 10s] [-codec libx264] <output>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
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
	length := flag.Duration("length", 10*time.Second, "length of the video")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() != 1 || *length <= 0 {
		return errors.New("usage: test-card [-length 10s] [-codec libx264] <output>")
	}
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	if err := target(ctx, g, "out", flag.Arg(0), *codec); err != nil {
		return err
	}

	// Without a duration, they'd run until the graph is cancelled
	if err := g.Parse(fmt.Sprintf("testsrc2=size=1280x720:rate=25:duration=%[1]g,format=yuv420p[out:0];"+
		"sine=frequency=440:beep_factor=4:sample_rate=48000:duration=%[1]g[out:1]", length.Seconds())); err != nil {
		return err
	}

	return g.Run(ctx)
}

// target adds a file to write to the graph, which closes it. Its video has a
// codec, and everything else is what the graph produces.
func target(ctx context.Context, g *graph.Graph, name, path, codec string) error {
	output, err := profile.OutputForFile(path)
	if err != nil {
		return err
	}
	video, err := profile.NewVideoProfile(codec)
	if err != nil {
		return err
	}
	w, err := writer.Create(ctx, path, output)
	if err != nil {
		return err
	}
	if _, err := g.AddTarget(name, w, graph.WithProfile(video)); err != nil {
		return errors.Join(err, w.Close())
	}
	return nil
}
