// waveform makes a video of a file's sound, with its waveform as it plays.
//
//	waveform [-color white] [-codec libx264] <input> <output>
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
	schema "github.com/mutablelogic/go-media/graph/schema"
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
	color := flag.String("color", "white", "color of the waveform, by name or as 0xRRGGBB")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: waveform [-color white] [-codec libx264] <input> <output>")
	}
	if err := file.Same(flag.Arg(1), flag.Arg(0)); err != nil {
		return err
	}
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	r, err := source(ctx, g, "in", flag.Arg(0))
	if err != nil {
		return err
	}
	if _, exists := r.FirstStream(profile.Audio); !exists {
		return errors.New("there's no sound")
	}
	if err := target(ctx, g, "out", flag.Arg(1), *codec); err != nil {
		return err
	}

	// The filter is given a name in the text, so its options can be changed. The
	// sound is linked to it, and to the output.
	if err := g.Parse("[in:a]aformat=channel_layouts=mono,showwaves@wave=s=1280x720:mode=cline:rate=25:scale=sqrt," +
		"format=yuv420p[out:0];[in:a][out:1]"); err != nil {
		return err
	}
	if err := g.Node("wave").SetOptions(schema.Opt("colors", *color)); err != nil {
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
