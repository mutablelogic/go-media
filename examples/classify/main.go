// classify prints when a recording has speech, music, silence or other sound.
//
//	classify <recording>
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	// Packages
	log "github.com/mutablelogic/go-media/log"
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
	if len(os.Args) != 2 {
		return errors.New("usage: classify <recording>")
	}

	ctx := context.Background()

	// Segments are short, so a change is found soon after it
	seg, err := segmenter.Open(ctx, os.Args[1], 16000,
		segmenter.WithSegments(2*time.Second),
		segmenter.WithMode(segmenter.ModeVADAggressive, 0, 0),
	)
	if err != nil {
		return err
	}
	defer seg.Close()

	// Join segments which follow each other and are of the same class
	var start, end time.Duration
	var class segmenter.Class
	show := func() {
		if end > start {
			fmt.Printf("%8.2fs to %8.2fs  %s\n", start.Seconds(), end.Seconds(), name(class))
		}
	}
	if err := seg.Decode(ctx, func(s *segmenter.Segment) error {
		if s.Class != class {
			show()
			start, class = s.Start, s.Class
		}
		end = s.Start + s.Duration
		return nil
	}); err != nil {
		return err
	}
	show()
	return nil
}

// name returns the name of a class, such as "speech"
func name(class segmenter.Class) string {
	return strings.ToLower(strings.TrimPrefix(class.String(), "Class"))
}
