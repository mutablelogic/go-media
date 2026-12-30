// pcm decodes the best audio stream of a file to 16 kHz mono samples, which
// speech recognition takes, and writes them to standard output, as signed
// 16-bit little-endian integers.
//
//	pcm <file or URL> > audio.pcm
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	log "github.com/mutablelogic/go-media/log"
	reader "github.com/mutablelogic/go-media/reader"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: pcm <file or URL> > audio.pcm")
	}
	ctx := context.Background()
	r, err := reader.Open(ctx, os.Args[1])
	if err != nil {
		return err
	}

	// The graph closes the reader, once it's added
	g := graph.New()
	defer g.Close()
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}

	// A frame target calls a function with each frame
	out := bufio.NewWriter(os.Stdout)
	if _, err := g.AddFrameTarget("out", func(f frame.Frame) error {
		audio := f.(*frame.AudioFrame)
		return binary.Write(out, binary.LittleEndian, audio.Int16(0)[:audio.NumSamples()])
	}); err != nil {
		return err
	}

	// Convert the best audio stream, and run until the end
	if err := g.Parse("[in:a]aresample=16000,aformat=sample_fmts=s16:channel_layouts=mono[out:0]"); err != nil {
		return err
	}
	if err := g.Run(ctx); err != nil {
		return err
	}
	return out.Flush()
}
