// stdin reads media from standard input, as it would from any io.Reader, and
// counts the packets and bytes of each stream, without decoding them.
//
// An io.Reader which isn't an io.Seeker can't be read backwards, so an MP4
// file needs its index at its start ("fast start").
//
//	cat audio.mp3 | stdin
package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"

	// Packages
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

func main() {
	ff.AVUtil_log_set_level(ff.AV_LOG_ERROR)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	// The format is found from the data. When it can't be, such as for raw
	// samples, reader.WithInput says what it is
	r, err := reader.NewReader(os.Stdin)
	if err != nil {
		return err
	}
	defer r.Close()

	packets, bytes := make(map[int]int), make(map[int]int)
	if err := r.Decode(context.Background(), func(p *ff.AVPacket) error {
		packets[p.StreamIndex()]++
		bytes[p.StreamIndex()] += p.Size()
		return nil
	}, nil); err != nil {
		return err
	}

	fmt.Println("Format:", r.Format().Name)
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		fmt.Printf("Stream %d: %s, %d packets, %d bytes\n", index, streams[index].Type(), packets[index], bytes[index])
	}
	return nil
}
