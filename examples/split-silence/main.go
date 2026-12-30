// split-silence splits a recording at its silences, into a mono WAV file for
// each part which isn't silent.
//
//	split-silence [-silence 500ms] [-threshold 0.01] <recording> <folder>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	segmenter "github.com/mutablelogic/go-media/segmenter"
	writer "github.com/mutablelogic/go-media/writer"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const sampleRate = 44100

func run() error {
	silence := flag.Duration("silence", segmenter.DefaultSilenceDuration, "how long a silence lasts, at least")
	threshold := flag.Float64("threshold", segmenter.DefaultSilenceThreshold, "how loud a silence is, at most, from 0 to 1")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: split-silence [-silence 500ms] [-threshold 0.01] <recording> <folder>")
	}
	seg, err := segmenter.Open(flag.Arg(0), sampleRate,
		segmenter.WithMode(segmenter.ModeSilence, *silence, *threshold),
	)
	if err != nil {
		return err
	}
	defer seg.Close()
	if err := os.MkdirAll(flag.Arg(1), 0o755); err != nil {
		return err
	}

	// The silences are segments too
	n := 0
	return seg.Decode(context.Background(), func(s *segmenter.Segment) error {
		if s.Class == segmenter.ClassSilence {
			return nil
		}
		n++
		path := filepath.Join(flag.Arg(1), fmt.Sprintf("part-%03d.wav", n))
		fmt.Printf("%s: %.2fs to %.2fs\n", path, s.Start.Seconds(), (s.Start + s.Duration).Seconds())
		return writeWAV(path, s.Samples, sampleRate)
	})
}

// writeWAV writes mono samples as a 16-bit WAV file
func writeWAV(path string, samples []float32, rate int) error {
	p, err := profile.NewAudioProfile("pcm_s16le")
	if err != nil {
		return err
	}
	if err := errors.Join(
		p.Set(profile.OptionSampleRate, rate),
		p.Set(profile.OptionSampleFormat, "s16"),
		p.Set(profile.OptionChannelLayout, "mono"),
	); err != nil {
		return err
	}
	audio, err := frame.NewAudioFrame(0)
	if err != nil {
		return err
	}
	defer audio.Close()
	if err := audio.FromFloat32(samples, rate, 1); err != nil {
		return err
	}
	w, err := writer.Create(path, profile.OutputWithName("wav"), writer.WithProfile(0, p))
	if err != nil {
		return err
	}
	return errors.Join(w.Encode(audio), w.Close())
}
