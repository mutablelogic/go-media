// send plays a file at its own speed to an address, until its end or Ctrl-C. Its
// streams are copied, so they need codecs which can be sent: H.264 and AAC can be
// sent to any of these.
//
//	send <file> rtmp://server/app/key
//	send <file> srt://server:9000
//	send <file> udp://239.0.0.1:9000?pkt_size=1316
//	send <file> tcp://server:9000
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"os/signal"
	"slices"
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
	if len(os.Args) != 3 {
		return errors.New("usage: send <file> <rtmp, srt, udp or tcp URL>")
	}
	format, err := formatOf(os.Args[2])
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	context.AfterFunc(ctx, cancel) // A second Ctrl-C ends the program

	r, err := reader.Open(ctx, os.Args[1])
	if err != nil {
		return err
	}
	defer r.Close()

	// Send each stream which the format can have
	output := profile.OutputWithName(format)
	var opts []writer.Opt
	streams := r.Streams()
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		if stream := streams[index]; output.Supports(stream) {
			opts = append(opts, writer.WithProfile(index, stream))
		} else {
			fmt.Fprintf(os.Stderr, "Stream %d is left out: %s can't have %v\n", index, format, stream.Par().CodecID())
		}
	}
	if len(opts) == 0 {
		return errors.New("there's nothing to send")
	}
	w, err := writer.Create(ctx, os.Args[2], output, opts...)
	if err != nil {
		return err
	}

	// Wait until each packet is due, from when the first one was sent
	var start time.Time
	var first time.Duration
	err = r.Decode(ctx, func(p *reader.Packet) error {
		if at, known := r.PacketTime(p); known {
			if start.IsZero() {
				start, first = time.Now(), at
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Until(start.Add(at - first))):
			}
		}
		return w.WritePacket(p)
	}, nil)
	if ctx.Err() != nil {
		err = nil // Ctrl-C isn't an error
	}
	return errors.Join(err, w.Close())
}

// formatOf returns the format which an address needs, when FFmpeg was built with
// its protocol
func formatOf(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	if !slices.Contains(reader.Protocols(), u.Scheme) {
		return "", fmt.Errorf("FFmpeg isn't built with the protocol %q", u.Scheme)
	}
	switch u.Scheme {
	case "rtmp", "rtmps":
		return "flv", nil
	case "srt", "udp", "tcp":
		return "mpegts", nil
	}
	return "", fmt.Errorf("can't send to %q", u.Scheme)
}
