// fingerprint prints a recording's duration, in seconds, and its Chromaprint
// fingerprint, which AcoustID identifies music with. It's made from the first
// two minutes, as AcoustID's own are.
//
//	fingerprint <file or URL>
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	log "github.com/mutablelogic/go-media/log"
	reader "github.com/mutablelogic/go-media/reader"
	chromaprint "github.com/mutablelogic/go-media/sys/chromaprint"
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
		return errors.New("usage: fingerprint <file or URL>")
	}
	g := graph.New()
	defer g.Close()
	ctx := context.Background()
	r, err := reader.Open(ctx, os.Args[1])
	if err != nil {
		return err
	}
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}

	// The fingerprint starts with the first frame, whose rate and channels
	// are those of the recording
	fp := chromaprint.NewChromaprint(chromaprint.ALGORITHM_DEFAULT)
	defer fp.Free()
	started := false
	if _, err := g.AddFrameTarget("fingerprint", func(f frame.Frame) error {
		audio := f.(*frame.AudioFrame)
		if !started {
			if err := fp.Start(audio.SampleRate(), audio.NumChannels()); err != nil {
				return err
			}
			started = true
		}
		// Two bytes for each 16-bit sample
		return fp.Write(audio.Bytes(0)[:audio.NumSamples()*audio.NumChannels()*2])
	}); err != nil {
		return err
	}

	// Chromaprint takes packed 16-bit samples
	if err := g.Parse("[in:a]atrim=end=120,aformat=sample_fmts=s16[fingerprint:0]"); err != nil {
		return err
	}
	if err := g.Run(ctx); err != nil {
		return err
	}
	if !started {
		return errors.New("there's no audio")
	}
	if err := fp.Finish(); err != nil {
		return err
	}
	result, err := fp.GetFingerprint()
	if err != nil {
		return err
	}
	fmt.Printf("DURATION=%d\nFINGERPRINT=%s\n", int(r.Duration().Seconds()), result)
	return nil
}
