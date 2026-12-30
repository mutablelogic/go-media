// split-times cuts a recording near given times, each at the closest silence, so
// words aren't cut in two. Without any times, it's cut at the file's chapters: a
// very short one is joined to the one before it.
//
//	split-times <recording> <folder> [<time>...]
//	split-times podcast.mp3 parts 1m30s 12m
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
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
	if len(os.Args) < 3 {
		return errors.New("usage: split-times <recording> <folder> [<time>...]")
	}
	var times []time.Duration
	for _, arg := range os.Args[3:] {
		t, err := time.ParseDuration(arg)
		if err != nil {
			return err
		}
		times = append(times, t)
	}
	if len(times) == 0 {
		var err error
		if times, err = chapters(os.Args[1]); err != nil {
			return err
		}
	}
	seg, err := segmenter.Open(os.Args[1], sampleRate,
		segmenter.WithBoundaries(times...),
		segmenter.WithMode(segmenter.ModeSilence, segmenter.MinSegmentDuration, 0),
	)
	if err != nil {
		return err
	}
	defer seg.Close()
	if err := os.MkdirAll(os.Args[2], 0o755); err != nil {
		return err
	}

	n := 0
	return seg.Decode(context.Background(), func(s *segmenter.Segment) error {
		n++
		path := filepath.Join(os.Args[2], fmt.Sprintf("part-%03d.wav", n))
		if err := sameFile(os.Args[1], path); err != nil {
			return err
		}
		fmt.Printf("%s: %.2fs to %.2fs\n", path, s.Start.Seconds(), (s.Start + s.Duration).Seconds())
		return writeWAV(path, s.Samples, sampleRate)
	})
}

// chapters returns the times which a file's chapters start at, after the first,
// without those which are too close to the one before to cut at
func chapters(path string) ([]time.Duration, error) {
	r, err := reader.Open(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var times []time.Duration
	for _, meta := range r.Metadata(gomedia.MetaChapter) {
		if chapter, ok := meta.Any().(gomedia.Chapter); ok && chapter.Start > 0 {
			times = append(times, chapter.Start)
		}
	}
	if len(times) == 0 {
		return nil, fmt.Errorf("%s has no chapters: give the times to cut it at", path)
	}
	slices.Sort(times)
	result := times[:1]
	for _, t := range times[1:] {
		if t-result[len(result)-1] >= segmenter.MinBoundaryInterval {
			result = append(result, t)
		}
	}
	return result, nil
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
