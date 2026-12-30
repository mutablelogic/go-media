// watermark puts a logo, or text, in the corner of a video.
//
//	watermark -logo logo.png <input> <output>
//	watermark -text "© A Person" -font Arial.ttf <input> <output>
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

var (
	flagLogo    = flag.String("logo", "", "picture to put over the video")
	flagText    = flag.String("text", "", "text to put over the video, which needs FFmpeg built with freetype")
	flagFont    = flag.String("font", "", "font file for the text")
	flagOpacity = flag.Float64("opacity", 0.6, "opacity, from 0 to 1")
	flagCodec   = flag.String("codec", "libx264", "video codec")
)

func run() error {
	flag.Parse()
	if flag.NArg() != 2 || (*flagLogo == "") == (*flagText == "") {
		return errors.New("usage: watermark -logo logo.png | -text text -font font.ttf [-opacity 0.6] [-codec libx264] <input> <output>")
	}
	if err := file.Same(flag.Arg(1), flag.Arg(0), *flagLogo); err != nil {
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
	if err := target(ctx, g, "out", flag.Arg(1), *flagCodec); err != nil {
		return err
	}
	var links string
	if *flagLogo != "" {
		// The logo is a sixth of the video's width, and is one frame, which
		// overlay repeats. Its height allows for pixels which aren't square, as
		// the video keeps its own.
		if _, err := source(ctx, g, "logo", *flagLogo); err != nil {
			return err
		}
		links = fmt.Sprintf("[logo:v]format=rgba,colorchannelmixer=aa=%g[logo];"+
			"[logo][in:v]scale=w=rw/6:h=rw/6*ref_sar*ih/iw/sar[mark];"+
			"[in:v][mark]overlay=W-w-20:H-h-20,format=yuv420p[out:0]", *flagOpacity)
	} else {
		// A filter which is added with its options has any text in them, which
		// needs escaping when the graph is text
		if _, err := g.AddFilter("text", "drawtext",
			schema.Opt("text", *flagText),
			schema.Opt("expansion", "none"),
			schema.Opt("fontfile", *flagFont),
			schema.Opt("fontsize", "h/20"),
			schema.Opt("fontcolor", "white"),
			schema.Opt("borderw", "2"),
			schema.Opt("alpha", fmt.Sprint(*flagOpacity)),
			schema.Opt("x", "w-tw-20"),
			schema.Opt("y", "h-th-20"),
		); err != nil {
			return err
		}
		links = "[in:v]null[text:0];[text:0]format=yuv420p[out:0]"
	}
	if _, exists := r.FirstStream(profile.Audio); exists {
		links += ";[in:a][out:1]"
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
