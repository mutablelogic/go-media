// speech-chunks cuts a recording at its pauses, into chunks of up to 30 seconds
// of 16 kHz samples, as speech recognition needs. Silence is left out. Each chunk is
// printed with what most of it is, as music may have speech before or after it.
//
//	speech-chunks <recording> <folder>
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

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

const (
	sampleRate = 16000
	maxLength  = 30 * time.Second
	threshold  = 0.0005 // How loud silence is, at most, so quiet speech isn't
)

func run() error {
	if len(os.Args) != 3 {
		return errors.New("usage: speech-chunks <recording> <folder>")
	}

	// The mode detects voices, so a pause is found when there's noise in it
	seg, err := segmenter.Open(os.Args[1], sampleRate,
		segmenter.WithSegments(maxLength),
		segmenter.WithMode(segmenter.ModeVADAggressive, 0, threshold),
	)
	if err != nil {
		return err
	}
	defer seg.Close()
	if err := os.MkdirAll(os.Args[2], 0o755); err != nil {
		return err
	}

	// A chunk's start is what to add to the times which speech recognition gives
	n := 0
	return seg.Decode(context.Background(), func(s *segmenter.Segment) error {
		if s.Class == segmenter.ClassSilence {
			return nil
		}
		n++
		path := filepath.Join(os.Args[2], fmt.Sprintf("chunk-%03d.wav", n))
		if err := sameFile(os.Args[1], path); err != nil {
			return err
		}
		class := strings.ToLower(strings.TrimPrefix(s.Class.String(), "Class"))
		fmt.Printf("%s: %.2fs to %.2fs, %s\n", path, s.Start.Seconds(), (s.Start + s.Duration).Seconds(), class)
		return writeWAV(path, s.Samples, sampleRate)
	})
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
