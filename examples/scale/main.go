// scale fits a video in a size, with black bars where its shape is different, and
// prints how it's encoded, which is what the graph produces.
//
//	scale [-width 1280] [-height 720] [-codec libx264] <input> <output>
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
	width := flag.Uint("width", 1280, "width of the output")
	height := flag.Uint("height", 720, "height of the output")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: scale [-width 1280] [-height 720] [-codec libx264] <input> <output>")
	}
	if err := file.Same(flag.Arg(1), flag.Arg(0)); err != nil {
		return err
	}

	// The nodes and links are added one at a time, so there's no text to escape
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	r, err := source(ctx, g, "in", flag.Arg(0))
	if err != nil {
		return err
	}
	if err := target(ctx, g, "out", flag.Arg(1), *codec); err != nil {
		return err
	}
	size := []schema.Option{schema.Opt("w", fmt.Sprint(*width)), schema.Opt("h", fmt.Sprint(*height))}
	for _, filter := range []struct {
		name string
		opts []schema.Option
	}{
		{"scale", append(size, schema.Opt("force_original_aspect_ratio", "decrease"), schema.Opt("reset_sar", "true"))},
		{"pad", append(size, schema.Opt("x", "(ow-iw)/2"), schema.Opt("y", "(oh-ih)/2"))},
		{"format", []schema.Option{schema.Opt("pix_fmts", "yuv420p")}},
	} {
		if _, err := g.AddFilter(filter.name, filter.name, filter.opts...); err != nil {
			return err
		}
	}
	links := [][2]string{{"in:v", "scale:0"}, {"scale:0", "pad:0"}, {"pad:0", "format:0"}, {"format:0", "out:0"}}
	if _, exists := r.FirstStream(profile.Audio); exists {
		links = append(links, [2]string{"in:a", "out:1"})
	}
	for _, link := range links {
		from, err := schema.ParsePad(link[0])
		if err != nil {
			return err
		}
		to, err := schema.ParsePad(link[1])
		if err != nil {
			return err
		}
		if err := g.Link(from, to); err != nil {
			return err
		}
	}

	// Nothing is written until the graph runs
	validation, err := g.Validate()
	if err != nil {
		return err
	}
	for _, p := range validation.Profiles {
		if f := p.Format; f.Type == schema.MediaVideo {
			fmt.Printf("%s: %s %dx%d %s at %s fps\n", p.Pad, p.Codec, f.Width, f.Height, f.PixelFormat, f.FrameRate)
		} else {
			fmt.Printf("%s: %s %d Hz %s\n", p.Pad, p.Codec, f.SampleRate, f.ChannelLayout)
		}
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
