// mix puts a voice over music, which is quieter while there's speech. It's as long
// as the voice.
//
//	mix <voice> <music> <output>
package main

import (
	"context"
	"errors"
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
	if len(os.Args) != 4 {
		return errors.New("usage: mix <voice> <music> <output>")
	}
	if err := file.Same(os.Args[3], os.Args[1], os.Args[2]); err != nil {
		return err
	}
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	if err := source(ctx, g, "voice", os.Args[1]); err != nil {
		return err
	}
	if err := source(ctx, g, "music", os.Args[2]); err != nil {
		return err
	}

	// The codec is the default of the output's format
	output, err := profile.OutputForFile(os.Args[3])
	if err != nil {
		return err
	}
	w, err := writer.Create(ctx, os.Args[3], output)
	if err != nil {
		return err
	}
	if _, err := g.AddTarget("out", w); err != nil {
		return errors.Join(err, w.Close())
	}

	// Both are made the same format, and the voice controls how much the music
	// is compressed
	const format = "aresample=48000,aformat=sample_fmts=fltp:channel_layouts=stereo"
	if err := g.Parse("[voice:a]" + format + ",asplit[control][speech];" +
		"[music:a]" + format + ",volume=0.5[background];" +
		"[background][control]sidechaincompress=threshold=0.03:ratio=4:attack=50:release=800[ducked];" +
		"[speech][ducked]amix=duration=first:normalize=0,alimiter=level=0[out:0]"); err != nil {
		return err
	}

	return g.Run(ctx)
}

// source adds a file to the graph, which closes it
func source(ctx context.Context, g *graph.Graph, name, path string) error {
	r, err := reader.Open(ctx, path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if _, err := g.AddSource(name, r); err != nil {
		return errors.Join(err, r.Close())
	}
	return nil
}
