// receive records a stream from a URL, or which is sent to it with -listen, until
// it ends or Ctrl-C. The streams are copied, and the file's format is from its
// extension.
//
// UDP has no end, so the recording ends when nothing arrives for a time, which is
// also the longest that Ctrl-C takes.
//
//	receive https://server/live.m3u8 recording.mp4
//	receive udp://239.0.0.1:9000 recording.ts
//	receive -listen rtmp://0.0.0.0:1935/live/key recording.mp4
//	receive -listen tcp://0.0.0.0:9000 recording.mp4
//	receive -listen srt://0.0.0.0:9000 recording.mp4
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	// Packages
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
	listen := flag.Bool("listen", false, "wait for a sender, with RTMP, TCP or SRT")
	timeout := flag.Duration("timeout", 10*time.Second, "end when nothing arrives for this long")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: receive [-listen] [-timeout 10s] <URL> <output>")
	}
	output, err := profile.OutputForFile(flag.Arg(1))
	if err != nil {
		return err
	}

	// A stream which has been going for hours is recorded from zero
	if err := output.Set("avoid_negative_ts", "make_zero"); err != nil {
		return err
	}

	// The options are given to the protocol
	option := "rw_timeout"
	if strings.HasPrefix(flag.Arg(0), "udp:") {
		option = "timeout" // UDP has its own
	}
	input := []reader.Opt{reader.WithInput("", fmt.Sprintf("%s=%d", option, timeout.Microseconds()))}

	// The recording carries on when a sender restarts, with earlier timestamps
	input = append(input, reader.WithContinuous())
	if *listen && strings.HasPrefix(flag.Arg(0), "srt:") {
		input = append(input, reader.WithInput("", "mode=listener"))
	} else if *listen {
		input = append(input, reader.WithInput("", "listen=1"))
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	context.AfterFunc(ctx, cancel) // A second Ctrl-C ends the program

	r, err := reader.Open(ctx, flag.Arg(0), input...)
	if err != nil {
		return err
	}
	defer r.Close()

	var opts []writer.Opt
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		if stream := streams[index]; output.Supports(stream) {
			opts = append(opts, writer.WithProfile(index, stream))
		} else {
			fmt.Fprintf(os.Stderr, "Stream %d is left out: %s can't have %v\n", index, output.Format, stream.Par().CodecID())
		}
	}
	if len(opts) == 0 {
		return errors.New("there's nothing to record")
	}
	w, err := writer.Create(ctx, flag.Arg(1), output, opts...)
	if err != nil {
		return err
	}

	// Ctrl-C ends the recording, with its file complete
	fmt.Fprintln(os.Stderr, "Recording: Ctrl-C to stop")
	var failed error
	err = r.Decode(ctx, func(p *reader.Packet) error {
		failed = w.WritePacket(p)
		return failed
	}, nil)
	if err != nil && failed == nil && ctx.Err() == nil {
		// Some protocols, such as RTMP, have an error when the sender goes away
		fmt.Fprintln(os.Stderr, "The stream ended:", err)
	}
	return errors.Join(failed, w.Close())
}
