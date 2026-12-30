// remux changes a file's container, such as MP4 to MKV, without encoding its
// streams again, so it's fast, and nothing is lost. The format is from the
// output's extension.
//
//	remux <input> <output>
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

	// Packages
	gomedia "github.com/mutablelogic/go-media"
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
	if len(os.Args) != 3 {
		return errors.New("usage: remux <input> <output>")
	}
	r, err := reader.Open(os.Args[1])
	if err != nil {
		return err
	}
	defer r.Close()
	output, err := profile.OutputForFile(os.Args[2])
	if err != nil {
		return err
	}

	// Copy each stream which the format can have, with the tags and chapters
	opts := []writer.Opt{
		writer.WithMetadata(r.Metadata()...),
		writer.WithMetadata(r.Metadata(gomedia.MetaChapter)...),
	}
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		stream := streams[index]
		if !output.Supports(stream) {
			fmt.Printf("Stream %d is left out: %s can't have %v %v\n", index, output.Format, stream.Type(), stream.Par().CodecID())
			continue
		}
		opts = append(opts, writer.WithProfile(index, stream))
	}
	w, err := writer.Create(os.Args[2], output, opts...)
	if err != nil {
		return err
	}

	// Each packet which is read is written, until the end, or Ctrl-C
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	return errors.Join(r.Decode(ctx, w.WritePacket, nil), w.Close())
}
