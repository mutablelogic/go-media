// live-speech prints when there's speech in a stream or from a microphone, as soon
// as each part of it ends, until Ctrl-C.
//
//	live-speech https://server/radio.mp3
//	live-speech -format avfoundation :0      # Microphone, on macOS
//	live-speech -format alsa default         # Microphone, on Linux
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
	format := flag.String("format", "", "format of the input, such as avfoundation or alsa")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: live-speech [-format avfoundation] <URL or device>")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	context.AfterFunc(ctx, cancel) // A second Ctrl-C ends the program

	// 16 kHz samples are what speech recognition needs
	seg, err := segmenter.Open(ctx, flag.Arg(0), 16000,
		segmenter.WithReaderOpt(reader.WithInput(*format)),
		segmenter.WithMode(segmenter.ModeVADAggressive, 0, 0),
	)
	if err != nil {
		return err
	}
	defer seg.Close()

	// What was said until Ctrl-C is a segment too
	fmt.Fprintln(os.Stderr, "Listening: Ctrl-C to stop")
	if err := seg.Decode(ctx, func(s *segmenter.Segment) error {
		if s.Class == segmenter.ClassSpeech {
			// s.Samples are the speech, such as for a transcriber
			fmt.Printf("%.2fs to %.2fs\n", s.Start.Seconds(), (s.Start + s.Duration).Seconds())
		}
		return nil
	}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
