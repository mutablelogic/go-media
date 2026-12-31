// probe prints a file's format, duration, streams, tags and chapters.
//
//	probe <file or URL>
package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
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
		return fmt.Errorf("usage: probe <file or URL>")
	}
	ctx := context.Background()
	r, err := reader.Open(ctx, os.Args[1])
	if err != nil {
		return err
	}
	defer r.Close()

	fmt.Println("Format:", r.Format().Name)
	fmt.Println("Duration:", r.Duration())

	// Streams are by index, in a map
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		stream := streams[index]
		fmt.Printf("Stream %d: %s", index, stream.Type())

		// There's no codec when FFmpeg can't decode it
		if codec := stream.Codec(); codec != nil {
			fmt.Printf(" %s", codec.Name)
		}

		meta := profile.NewProfileMeta(stream)
		if v := meta.ProfileMetaVideo; v != nil && v.Width != nil && v.Height != nil {
			fmt.Printf(" %dx%d", *v.Width, *v.Height)
			if rate := r.FrameRate(index); rate.Num() > 0 {
				fmt.Printf(" %.4g fps", rate.Float(1))
			}
			if r.Mirrored(index) {
				fmt.Print(" mirrored")
			}
			if angle := r.Rotation(index); angle != 0 {
				fmt.Printf(" rotated %d degrees", angle)
			}
			if r.Color(index).IsHDR() {
				fmt.Print(" HDR")
			}
		}
		if a := meta.ProfileMetaAudio; a != nil && a.SampleRate != nil && a.ChannelLayout != nil {
			fmt.Printf(" %d Hz %s", *a.SampleRate, *a.ChannelLayout)
		}
		fmt.Println()
	}

	// Without a key, the metadata is every tag, but not artwork or chapters
	for _, tag := range r.Metadata() {
		fmt.Printf("%s: %s\n", tag.Key(), tag.Value())
	}
	for _, artwork := range r.Metadata(gomedia.MetaArtwork) {
		fmt.Printf("Artwork: %s, %d bytes\n", artwork.Value(), len(artwork.Bytes()))
	}
	for _, meta := range r.Metadata(gomedia.MetaChapter) {
		if chapter, ok := meta.Any().(gomedia.Chapter); ok {
			fmt.Printf("Chapter: %v to %v %s\n", chapter.Start, chapter.End, chapter.Metadata["title"])
		}
	}
	return nil
}
