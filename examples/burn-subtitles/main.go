// burn-subtitles draws a video's subtitles on its pictures, for where they can't be turned
// on, such as a website. They're the video's own, or a file's, such as SRT, WebVTT or ASS.
//
//	burn-subtitles [-stream 1] <input> <output>
//	burn-subtitles -file subtitles.srt [-style FontSize=30] <input> <output>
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
	path := flag.String("file", "", "file with the subtitles, which is otherwise the video")
	stream := flag.Uint("stream", 0, "which of its text subtitles, from zero")
	style := flag.String("style", "", "changes to the ASS style, such as FontName=Arial,FontSize=30")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: burn-subtitles [-file subtitles.srt] [-stream 0] [-style FontSize=30] [-codec libx264] <input> <output>")
	}
	if err := file.Same(flag.Arg(1), flag.Arg(0), *path); err != nil {
		return err
	}
	if *path == "" {
		*path = flag.Arg(0)
	}
	if _, err := graph.Filter("subtitles"); err != nil {
		return fmt.Errorf("FFmpeg isn't built with libass: %w", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	g := graph.New()
	defer g.Close()
	r, err := source(ctx, g, "in", flag.Arg(0))
	if err != nil {
		return err
	}
	if err := target(ctx, g, "out", flag.Arg(1), *codec); err != nil {
		return err
	}

	// The filter opens the file itself. Added with its options, a path doesn't need escaping
	opts := []schema.Option{schema.Opt("filename", *path), schema.Opt("stream_index", fmt.Sprint(*stream))}
	if *style != "" {
		opts = append(opts, schema.Opt("force_style", *style))
	}
	if _, err := g.AddFilter("text", "subtitles", opts...); err != nil {
		return err
	}
	links := "[in:v]null[text:0];[text:0]format=yuv420p[out:0]"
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
