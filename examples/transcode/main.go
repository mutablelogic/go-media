// transcode converts a file to another format, which is from the output's
// extension, with a choice of codecs, bitrate and size.
//
// A codec which is "none" leaves its stream out, such as the video of an MP3,
// which would otherwise be its cover.
//
//	transcode [-video libx264] [-audio aac] [-bitrate 2000000] [-width 640] <input> <output>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
)

var (
	flagVideo   = flag.String("video", "", "video codec, none, or the format's default")
	flagAudio   = flag.String("audio", "", "audio codec, none, or the format's default")
	flagBitrate = flag.Uint64("bitrate", 0, "bits a second of video, or the codec's default")
	flagWidth   = flag.Uint("width", 0, "width of video, keeping its shape, or its own")
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	flag.Parse()
	if flag.NArg() != 2 {
		return errors.New("usage: transcode [flags] <input> <output>")
	}

	if err := sameFile(flag.Arg(0), flag.Arg(1)); err != nil {
		return err
	}

	// The graph closes the reader and writer once they're added to it
	g := graph.New()
	defer g.Close()
	r, err := reader.Open(flag.Arg(0))
	if err != nil {
		return err
	}
	if _, err := g.AddSource("in", r); err != nil {
		return errors.Join(err, r.Close())
	}

	output, err := profile.OutputForFile(flag.Arg(1))
	if err != nil {
		return err
	}
	opts, err := profiles()
	if err != nil {
		return err
	}
	w, err := writer.Create(flag.Arg(1), output, writer.WithMetadata(r.Metadata()...))
	if err != nil {
		return err
	}
	if _, err := g.AddTarget("out", w, opts...); err != nil {
		return errors.Join(err, w.Close())
	}

	// Link the first video and audio streams, if the input has them, and
	// they're wanted
	_, video := r.FirstStream(profile.Video)
	_, audio := r.FirstStream(profile.Audio)
	video, audio = video && *flagVideo != "none", audio && *flagAudio != "none"
	var links []string
	if video && *flagWidth > 0 {
		// The height is even, as most codecs need
		links = append(links, fmt.Sprintf("[in:v]scale=%d:-2[out:0]", *flagWidth))
	} else if video {
		links = append(links, "[in:v][out:0]")
	}
	if audio {
		links = append(links, "[in:a][out:1]")
	}
	if err := g.Parse(strings.Join(links, ";")); err != nil {
		return err
	}

	// Print how each stream is encoded, then run until the end, or Ctrl-C
	validation, err := g.Validate()
	if err != nil {
		return err
	}
	for _, p := range validation.Profiles {
		switch p.Format.Type {
		case schema.MediaVideo:
			fmt.Printf("%s %dx%d at %s fps\n", p.Codec, p.Format.Width, p.Format.Height, p.Format.FrameRate)
		case schema.MediaAudio:
			fmt.Printf("%s %d Hz %s\n", p.Codec, p.Format.SampleRate, p.Format.ChannelLayout)
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	return g.Run(ctx)
}

// profiles returns the codecs and options which the flags choose. What isn't
// set, such as the size, is what the graph produces
func profiles() ([]graph.TargetOpt, error) {
	var opts []graph.TargetOpt
	if *flagVideo != "" && *flagVideo != "none" {
		p, err := profile.NewVideoProfile(*flagVideo)
		if err != nil {
			return nil, err
		}
		if *flagBitrate > 0 {
			if err := p.Set(profile.OptionVideoBitrate, *flagBitrate); err != nil {
				return nil, err
			}
		}
		opts = append(opts, graph.WithProfile(p))
	} else if *flagBitrate > 0 {
		return nil, errors.New("-bitrate needs -video")
	}
	if *flagAudio != "" && *flagAudio != "none" {
		p, err := profile.NewAudioProfile(*flagAudio)
		if err != nil {
			return nil, err
		}
		opts = append(opts, graph.WithProfile(p))
	}
	return opts, nil
}

// sameFile returns an error when the output is the input, which writing would
// destroy while it's still being read
func sameFile(input, output string) error {
	in, err := os.Stat(input)
	if err != nil {
		return nil // It's a URL
	}
	if out, err := os.Stat(output); err == nil && os.SameFile(in, out) {
		return fmt.Errorf("%s is the input too", output)
	}
	return nil
}
