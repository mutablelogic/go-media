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
	"math"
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
		if s.Class == segmenter.ClassSilence && !loud(s.Samples, *threshold) {
			return nil
		}
		n++
		path := filepath.Join(flag.Arg(1), fmt.Sprintf("part-%03d.wav", n))
		if err := sameFile(flag.Arg(0), path); err != nil {
			return err
		}
		fmt.Printf("%s: %.2fs to %.2fs\n", path, s.Start.Seconds(), (s.Start + s.Duration).Seconds())
		return writeWAV(path, s.Samples, sampleRate)
	})
}

// loud returns whether any part of the samples is as loud as the threshold. The
// class of a segment is from its average, so short sounds in it are silence.
func loud(samples []float32, threshold float64) bool {
	const size = sampleRate / 10 // 100ms, as the segmenter measures
	for len(samples) > 0 {
		n := min(size, len(samples))
		var sum float64
		for _, sample := range samples[:n] {
			sum += float64(sample) * float64(sample)
		}
		if math.Sqrt(sum/float64(n)) >= threshold {
			return true
		}
		samples = samples[n:]
	}
	return false
}

// sameFile returns an error when the output is the input, which it would write over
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
