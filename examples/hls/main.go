// hls streams a file or a device as an HLS playlist and its segments, in a folder
// which a web server can serve. Old segments are deleted.
//
//	hls holiday.mp4 www
//	hls -format avfoundation 0:0 www      # Camera and microphone, on macOS
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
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

const (
	segment = 2 // Length of each segment, in seconds
	keep    = 5 // Number of segments in the playlist
)

func run() error {
	format := flag.String("format", "", "format of the input, such as avfoundation or v4l2")
	codec := flag.String("codec", "libx264", "video codec")
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: hls [-format avfoundation] [-codec libx264] <file or device> <folder>")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	context.AfterFunc(ctx, cancel) // A second Ctrl-C ends the program

	r, err := reader.Open(ctx, flag.Arg(0), reader.WithInput(*format), reader.WithContinuous())
	if err != nil {
		return err
	}
	_, video := r.FirstStream(profile.Video)
	_, audio := r.FirstStream(profile.Audio)

	// The duration of some files isn't known, nor that of a live stream
	remote := strings.Contains(flag.Arg(0), "://") && !strings.HasPrefix(flag.Arg(0), "file://")
	file := r.Duration() > 0 || (!remote && !r.IsDevice())
	g := graph.New()
	defer g.Close()
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}

	if err := os.MkdirAll(flag.Arg(1), 0o755); err != nil {
		return err
	}
	output := profile.OutputWithName("hls")
	if err := errors.Join(
		output.Set("hls_time", segment),
		output.Set("hls_list_size", keep),
		output.Set("hls_flags", "delete_segments"),
	); err != nil {
		return err
	}
	w, err := writer.Create(ctx, filepath.Join(flag.Arg(1), "index.m3u8"), output)
	if err != nil {
		return err
	}

	// A segment starts with a keyframe, so there's one at least every 25 frames
	v, err := profile.NewVideoProfile(*codec)
	if err != nil {
		return err
	}
	if err := v.Set(profile.OptionKeyframeInterval, 25); err != nil {
		return err
	}
	a, err := profile.NewAudioProfile("aac")
	if err != nil {
		return err
	}
	if _, err := g.AddTarget("out", w, graph.WithProfile(v), graph.WithProfile(a)); err != nil {
		return errors.Join(err, w.Close())
	}

	// A file is read at its own speed, as a device is
	var links []string
	if video {
		filters := "format=yuv420p"
		if file {
			filters += ",realtime"
		}
		links = append(links, "[in:v]"+filters+"[out:0]")
	}
	if audio {
		filters := "anull"
		if file {
			filters = "arealtime"
		}
		links = append(links, "[in:a]"+filters+"[out:1]")
	}
	if err := g.Parse(strings.Join(links, ";")); err != nil {
		return err
	}

	// Ctrl-C ends the playlist, so players know there's no more
	if err := g.Run(ctx); err != ctx.Err() {
		return err
	}
	return nil
}
