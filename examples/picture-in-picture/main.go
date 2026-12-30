// picture-in-picture puts one video in the corner of another, whose sound and
// length are kept.
//
//	picture-in-picture [-codec libx264] <video> <small video> <output>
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
	file "github.com/mutablelogic/go-media/examples/internal/file"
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
	flag.Parse()
	if flag.NArg() != 3 {
		return errors.New("usage: picture-in-picture [-codec libx264] <video> <small video> <output>")
	}
	if err := file.Same(flag.Arg(2), flag.Arg(0), flag.Arg(1)); err != nil {
		return err
	}
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	r, err := source(ctx, g, "main", flag.Arg(0))
	if err != nil {
		return err
	}
	if _, err := source(ctx, g, "small", flag.Arg(1)); err != nil {
		return err
	}
	if err := target(ctx, g, "out", flag.Arg(2), *codec); err != nil {
		return err
	}

	// A quarter of the main video's width, with a border, in the bottom right
	// corner. It goes when it ends, if that's before the main one does.
	// Each is scaled to square pixels, so neither is squashed.
	links := "[main:v]scale=-2:ih:reset_sar=1,split[screen][size];" +
		"[small:v][size]scale=w=rw/4:h=-2:reset_sar=1,pad=iw+4:ih+4:2:2:white[corner];" +
		"[screen][corner]overlay=W-w-20:H-h-20:eof_action=pass,format=yuv420p[out:0]"
	if _, exists := r.FirstStream(profile.Audio); exists {
		links += ";[main:a][out:1]"
	}
	if err := g.Parse(links); err != nil {
		return err
	}

	return g.Run(ctx)
}

// source adds a file to the graph, which closes it
func source(ctx context.Context, g *graph.Graph, name, path string) (*reader.Reader, error) {
	r, err := reader.Open(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := g.AddSource(name, r); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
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
