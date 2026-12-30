// concat joins videos, one after the other, which may have different sizes, frame
// rates and sound. One without sound is silent.
//
//	concat [-width 1280] [-height 720] [-codec libx264] <output> <input>...
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"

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
	width := flag.Uint("width", 1280, "width of the output")
	height := flag.Uint("height", 720, "height of the output")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() < 2 {
		return errors.New("usage: concat [-width 1280] [-height 720] [-codec libx264] <output> <input>...")
	}
	inputs := flag.Args()[1:]
	if err := file.Same(flag.Arg(0), inputs...); err != nil {
		return err
	}
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	if err := target(ctx, g, "out", flag.Arg(0), *codec); err != nil {
		return err
	}

	// The concat filter needs every video, and every sound, to be the same
	var links, pads strings.Builder
	for i, path := range inputs {
		r, err := source(ctx, g, fmt.Sprint("clip", i), path)
		if err != nil {
			return err
		}
		if _, exists := r.FirstStream(profile.Video); !exists {
			return fmt.Errorf("%s has no video", path)
		}
		fmt.Fprintf(&links, "[clip%d:v]scale=%[2]d:%[3]d:force_original_aspect_ratio=decrease:reset_sar=1,"+
			"pad=%[2]d:%[3]d:-1:-1,fps=25,format=yuv420p[v%[1]d];", i, *width, *height)
		if _, exists := r.FirstStream(profile.Audio); exists {
			fmt.Fprintf(&links, "[clip%d:a]", i)
		} else if r.Duration() <= 0 {
			return fmt.Errorf("%s has no sound, and its length isn't known", path)
		} else {
			fmt.Fprintf(&links, "anullsrc,atrim=duration=%g,", r.Duration().Seconds())
		}
		fmt.Fprintf(&links, "aresample=48000,aformat=sample_fmts=fltp:channel_layouts=stereo[a%d];", i)
		fmt.Fprintf(&pads, "[v%[1]d][a%[1]d]", i)
	}
	if err := g.Parse(fmt.Sprintf("%s%sconcat=n=%d:v=1:a=1[out:0][out:1]", links.String(), pads.String(), len(inputs))); err != nil {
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
