// extract-audio writes the sound of a video as M4A, with the video's tags and
// artwork.
//
//	extract-audio <video> <output.m4a>
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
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
	if len(os.Args) != 3 {
		return errors.New("usage: extract-audio <video> <output.m4a>")
	}
	if err := sameFile(os.Args[1], os.Args[2]); err != nil {
		return err
	}
	g := graph.New()
	defer g.Close()
	r, err := reader.Open(os.Args[1])
	if err != nil {
		return err
	}
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}

	aac, err := profile.NewAudioProfile("aac")
	if err != nil {
		return err
	}
	if err := aac.Set(profile.OptionAudioBitrate, 128000); err != nil {
		return err
	}

	// "ipod" is FFmpeg's name for M4A
	w, err := writer.Create(os.Args[2], profile.OutputWithName("ipod"),
		writer.WithMetadata(r.Metadata()...),
		writer.WithMetadata(r.Metadata(gomedia.MetaArtwork)...),
	)
	if err != nil {
		return err
	}
	if _, err := g.AddTarget("out", w, graph.WithProfile(aac)); err != nil {
		return errors.Join(err, w.Close())
	}
	if err := g.Parse("[in:a][out:0]"); err != nil {
		return err
	}
	return g.Run(context.Background())
}

// sameFile returns an error when the output is the input, which writing would
// destroy while it's still being read
func sameFile(input, output string) error {
	in, err := os.Stat(input)
	if err != nil {
		return nil // It's a URL
	}
	if out, err := os.Stat(output); err == nil && os.SameFile(in, out) {
		return fmt.Errorf("%s is the input too", output)
	}
	return nil
}
