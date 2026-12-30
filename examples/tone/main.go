// tone generates a tone in Go, and encodes it as FLAC.
//
//	tone [-hz 440] [-length 2s] <output.flac>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"os"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	log "github.com/mutablelogic/go-media/log"
	profile "github.com/mutablelogic/go-media/profile"
	writer "github.com/mutablelogic/go-media/writer"
)

const (
	sampleRate = 48000
	channels   = 2
	volume     = 0.5
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (result error) {
	hz := flag.Float64("hz", 440, "frequency of the tone")
	length := flag.Duration("length", 2*time.Second, "length of the tone")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: tone [-hz 440] [-length 2s] <output.flac>")
	}

	p, err := profile.NewAudioProfile("flac")
	if err != nil {
		return err
	}
	if err := errors.Join(
		p.Set(profile.OptionSampleRate, sampleRate),
		p.Set(profile.OptionSampleFormat, "s16"),
		p.Set(profile.OptionChannelLayout, "stereo"),
	); err != nil {
		return err
	}
	ctx := context.Background()
	w, err := writer.Create(ctx, flag.Arg(0), profile.OutputWithName("flac"),
		writer.WithProfile(0, p),
		writer.WithMetadata(gomedia.NewMetadata("title", fmt.Sprintf("%g Hz tone", *hz))),
	)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, w.Close()) }()

	audio, err := frame.NewAudioFrame(0)
	if err != nil {
		return err
	}
	defer audio.Close()

	// Frames can have any number of samples: the writer divides them into
	// those which the codec takes, and converts them to its sample format
	total := int(length.Seconds() * sampleRate)
	samples := make([]float32, 1000*channels)
	for start := 0; start < total; start += len(samples) / channels {
		samples = samples[:min(len(samples), (total-start)*channels)]
		for i := range samples {
			t := float64(start+i/channels) / sampleRate
			samples[i] = float32(volume * math.Sin(2*math.Pi**hz*t))
		}
		if err := audio.FromFloat32(samples, sampleRate, channels); err != nil {
			return err
		}
		if err := w.Encode(audio); err != nil {
			return err
		}
	}
	return nil
}
