// segment-raw reads raw samples from standard input, such as from a microphone or
// another program, and prints each segment as soon as it ends.
//
//	ffmpeg -i talk.mp3 -f s16le -ar 16000 -ac 1 - | segment-raw
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	// Packages
	log "github.com/mutablelogic/go-media/log"
	reader "github.com/mutablelogic/go-media/reader"
	segmenter "github.com/mutablelogic/go-media/segmenter"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	format := flag.String("format", "s16le", "format of the samples, such as s16le or f32le")
	rate := flag.Int("rate", 16000, "sample rate")
	layout := flag.String("layout", "mono", "channel layout, such as mono or stereo")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("usage: segment-raw [-format s16le] [-rate 16000] [-layout mono] < samples")
	}

	// Raw samples don't say what they are, so the options do
	seg, err := segmenter.NewReader(os.Stdin, *rate,
		segmenter.WithReaderOpt(reader.WithInput(*format, fmt.Sprintf("sample_rate=%d", *rate), "ch_layout="+*layout)),
		segmenter.WithMode(segmenter.ModeVADAggressive, 0, 0),
	)
	if err != nil {
		return err
	}
	defer seg.Close()
	return seg.Decode(context.Background(), func(s *segmenter.Segment) error {
		fmt.Printf("%8.2fs %6.2fs  %-7s peak %.2f\n", s.Start.Seconds(), s.Duration.Seconds(), name(s.Class), s.Stats.Peak)
		return nil
	})
}

// name returns the name of a class, such as "speech"
func name(class segmenter.Class) string {
	return strings.ToLower(strings.TrimPrefix(class.String(), "Class"))
}
