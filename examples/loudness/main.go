// loudness prints how loud a file's sound is, and how loud it is once it's
// normalised, in LUFS. Both are measured by functions which the graph calls.
//
//	loudness [-target -16] <file or URL>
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
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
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
	target := flag.Float64("target", -16, "loudness to normalise to, from -70 to -5")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: loudness [-target -16] <file or URL>")
	}
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	r, err := reader.Open(ctx, flag.Arg(0))
	if err != nil {
		return err
	}
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}
	if _, exists := r.FirstStream(profile.Audio); !exists {
		return errors.New("there's no sound")
	}

	// The target has two inputs, whose frames are of stream 0 and 1. A program
	// could also use their samples, such as to play them.
	var loudness [2]string
	if _, err := g.AddFrameTarget("measure", func(f frame.Frame) error {
		if value, exists := f.(*frame.AudioFrame).Metadata()["lavfi.r128.I"]; exists {
			loudness[f.Stream()] = value // Of everything until now
		}
		return nil
	}); err != nil {
		return err
	}

	// A source's stream can be linked more than once
	if err := g.Parse(fmt.Sprintf("[in:a]ebur128=metadata=1:framelog=quiet[measure:0];"+
		"[in:a]loudnorm=I=%g:TP=-1.5,ebur128=metadata=1:framelog=quiet[measure:1]", *target)); err != nil {
		return err
	}

	if err := g.Run(ctx); err != nil {
		return err
	}
	fmt.Printf("%s LUFS, and %s LUFS once it's normalised\n", loudness[0], loudness[1])
	return nil
}
