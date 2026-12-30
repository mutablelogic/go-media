// record records a camera and microphone, until Ctrl-C, or for a length of
// time. Each device is given as FFmpeg's name for its format, and its address,
// which "list devices" and docs/devices.md help to find.
//
//	record [-length 10s] <output.mp4> avfoundation 0:0                   # macOS
//	record [-length 10s] <output.mp4> v4l2 /dev/video0 alsa default      # Linux
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

func main() {
	ff.AVUtil_log_set_level(ff.AV_LOG_ERROR)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	length := flag.Duration("length", 0, "how long to record, or until Ctrl-C")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() != 3 && flag.NArg() != 5 {
		return errors.New("usage: record [-length 10s] [-codec libx264] <output.mp4> <format> <device> [<format> <device>]")
	}

	g := graph.New()
	defer g.Close()

	// Use the first video and the first audio which the devices have
	video, audio := "", ""
	for i := 1; i < flag.NArg(); i += 2 {
		name := fmt.Sprintf("device%d", i/2)
		r, err := reader.Open(flag.Arg(i+1), reader.WithInput(flag.Arg(i)))
		if err != nil {
			return err
		}
		// The time between when the devices start is kept
		if _, err := g.AddSource(name, r, graph.WithSharedClock()); err != nil {
			return errors.Join(err, r.Close())
		}
		for _, stream := range r.Streams() {
			switch stream.Type() {
			case profile.CodecType(ff.AVMEDIA_TYPE_VIDEO):
				if video == "" {
					video = name
				}
			case profile.CodecType(ff.AVMEDIA_TYPE_AUDIO):
				if audio == "" {
					audio = name
				}
			}
		}
	}

	h264, err := profile.NewVideoProfile(*codec)
	if err != nil {
		return err
	}
	w, err := writer.Create(flag.Arg(0), profile.OutputWithName("mp4"))
	if err != nil {
		return err
	}
	if _, err := g.AddTarget("out", w, graph.WithProfile(h264)); err != nil {
		return errors.Join(err, w.Close())
	}
	if video != "" {
		if err := g.Parse("[" + video + ":v]format=yuv420p[out:0]"); err != nil {
			return err
		}
	}
	if audio != "" {
		if err := g.Parse("[" + audio + ":a][out:1]"); err != nil {
			return err
		}
	}

	// Cancelling the context ends the recording, with its file complete
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if *length > 0 {
		ctx, cancel = context.WithTimeout(ctx, *length)
		defer cancel()
	}
	fmt.Fprintln(os.Stderr, "Recording: Ctrl-C to stop")
	if err := g.Run(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
