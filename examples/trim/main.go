// trim copies part of a file, without encoding it again, so it's fast, and its
// quality is kept. Times are such as 1m30s, and it's to the end without the second.
// Video can only start at a keyframe, so it may start before the time, which is
// printed.
//
//	trim <input> <output> <from> [to]
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"slices"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	file "github.com/mutablelogic/go-media/examples/internal/file"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 4 && len(os.Args) != 5 {
		return errors.New("usage: trim <input> <output> <from> [to]")
	}
	if err := file.Same(os.Args[2], os.Args[1]); err != nil {
		return err
	}
	var times [2]time.Duration
	for i, arg := range os.Args[3:] {
		var err error
		if times[i], err = time.ParseDuration(arg); err != nil {
			return err
		}
	}
	from, to := times[0], times[1]

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	r, err := reader.Open(ctx, os.Args[1])
	if err != nil {
		return err
	}
	defer r.Close()
	if length := r.Duration(); from < 0 || to < 0 || (to > 0 && to <= from) || (length > 0 && from >= length) {
		return fmt.Errorf("the times aren't in the file, which is %v long", length.Round(time.Millisecond))
	}
	output, err := profile.OutputForFile(os.Args[2])
	if err != nil {
		return err
	}

	// Where it starts, which the chapters are moved by
	start, err := r.KeyframeBefore(ctx, from)
	if err != nil {
		return err
	}
	opts := []writer.Opt{writer.WithMetadata(r.Metadata()...)}
	for _, meta := range r.Metadata(gomedia.MetaChapter) {
		if chapter, ok := meta.Any().(gomedia.Chapter); ok && chapter.End > start && (to == 0 || chapter.Start < to) {
			if to > 0 {
				chapter.End = min(chapter.End, to)
			}
			chapter.Start, chapter.End = max(0, chapter.Start-start), chapter.End-start
			opts = append(opts, writer.WithMetadata(gomedia.NewMetadata(gomedia.MetaChapter, chapter)))
		}
	}
	if output.SupportsArtwork() {
		opts = append(opts, writer.WithMetadata(r.Metadata(gomedia.MetaArtwork)...))
	}

	// Copy each stream which the format can have
	copied := 0
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		if output.Supports(streams[index]) {
			opts = append(opts, writer.WithProfile(index, streams[index]))
			copied++
		}
	}
	if copied == 0 {
		return fmt.Errorf("%s can't have any of the streams", output.Format)
	}
	w, err := writer.Create(ctx, os.Args[2], output, opts...)
	if err != nil {
		return err
	}
	fmt.Println("Starts at", start.Round(time.Millisecond))
	return errors.Join(r.Decode(ctx, w.WritePacket, nil, reader.WithRange(from, to)), w.Close())
}
