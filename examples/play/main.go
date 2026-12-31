//go:build sdl

// play plays a file, URL or device in a window, with SDL 3, so it's only built with the
// tag "sdl". See the player package for the keys. It prints which subtitles the key shows.
//
//	play [-volume 0.5] [-fullscreen] [-subtitles file.srt] [-filter hflip] <file or url>
//	play -format avfoundation 0:0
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
	schema "github.com/mutablelogic/go-media/graph/schema"
	log "github.com/mutablelogic/go-media/log"
	player "github.com/mutablelogic/go-media/player"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	volume := flag.Float64("volume", 1, "volume, from 0 to 1")
	fullscreen := flag.Bool("fullscreen", false, "fill the display")
	subtitles := flag.String("subtitles", "", "file of subtitles to show, rather than the video's own")
	filter := flag.String("filter", "", "FFmpeg filter for the video, such as hflip, which can't seek")
	format := flag.String("format", "", "input format, such as avfoundation for a Mac's camera")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: play [-volume 0.5] [-fullscreen] [-subtitles file.srt] [-filter hflip] [-format name] <file or url>")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	r, err := reader.Open(ctx, flag.Arg(0), reader.WithInput(*format))
	if err != nil {
		return err
	}
	defer r.Close()

	show := func(stream int) { fmt.Println("Subtitles:", describe(r, stream, *subtitles)) }
	opts := []player.Opt{player.WithTitle(filepath.Base(flag.Arg(0))), player.WithVolume(*volume), player.WithSubtitlesFunc(show)}
	if *fullscreen {
		opts = append(opts, player.WithFullscreen())
	}
	p, err := player.New(opts...)
	if err != nil {
		return err
	}
	defer p.Close()
	if *subtitles != "" {
		if err := loadSubtitles(ctx, p, *subtitles); err != nil {
			return fmt.Errorf("%s: %w", *subtitles, err)
		}
	}
	if *filter == "" {
		return p.Play(ctx, r)
	}
	return playFiltered(ctx, p, r, *filter)
}

// describe returns what's known about subtitles, such as "eng, Full (subrip, stream 2)"
func describe(r *reader.Reader, stream int, path string) string {
	if stream == player.NoSubtitles {
		return "off"
	} else if stream < 0 {
		return filepath.Base(path)
	}
	s, ok := r.Streams()[stream].(*profile.StreamProfile)
	if !ok {
		return fmt.Sprintf("stream %d", stream)
	}
	var names, about []string
	for _, key := range []string{"language", "title"} {
		for _, meta := range s.Metadata() {
			if meta.Key() == key && meta.Value() != "" {
				names = append(names, meta.Value())
			}
		}
	}
	if codec := s.Codec(); codec != nil {
		about = append(about, codec.Name)
	}
	if s.Disposition().Is(ff.AV_DISPOSITION_FORCED) {
		about = append(about, "forced")
	}
	about = append(about, fmt.Sprintf("stream %d", stream))
	return strings.TrimSpace(strings.Join(names, ", ") + " (" + strings.Join(about, ", ") + ")")
}

func loadSubtitles(ctx context.Context, p *player.Player, path string) error {
	r, err := reader.Open(ctx, path)
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = p.LoadSubtitles(ctx, r)
	return err
}

// playFiltered plays a reader through a graph, which has a filter for its video
func playFiltered(ctx context.Context, p *player.Player, r *reader.Reader, filter string) error {
	g := graph.New()
	defer g.Close()
	if _, err := g.AddSource("in", r); err != nil {
		return err
	} else if _, err := g.AddFrameTarget("player", p.Frame); err != nil {
		return err
	} else if err := g.Parse("[in:v]" + filter + "[player:0]"); err != nil {
		return err
	}
	if _, ok := r.BestStream(profile.Audio); ok {
		if err := g.Link(schema.Pad{Node: "in", Pad: "a"}, schema.Pad{Node: "player", Pad: "1"}); err != nil {
			return err
		}
	}
	return p.Run(ctx, g.Run)
}
