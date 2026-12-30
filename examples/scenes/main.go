// scenes prints the scenes of a video as JSON: when each starts, whether with a
// cut or a fade, and the measurements of its best frame.
//
//	scenes <video>
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"

	// Packages
	log "github.com/mutablelogic/go-media/log"
	thumbnailer "github.com/mutablelogic/go-media/thumbnailer"
)

func main() {
	log.SetLevel(slog.LevelError)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type scene struct {
	Start      float64 `json:"start"`    // In seconds
	Duration   float64 `json:"duration"` // In seconds
	Transition string  `json:"transition"`
	Best       *best   `json:"best,omitempty"` // Not when every frame is blank
}

type best struct {
	Time          float64 `json:"time"` // In seconds
	Score         float64 `json:"score"`
	Brightness    float64 `json:"brightness"`
	Contrast      float64 `json:"contrast"`
	Sharpness     float64 `json:"sharpness"`
	Colourfulness float64 `json:"colourfulness"`
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: scenes <video>")
	}
	ctx := context.Background()
	t, err := thumbnailer.Open(ctx, os.Args[1])
	if err != nil {
		return err
	}
	defer t.Close()
	analysis, err := t.Analyse(ctx)
	if err != nil {
		return err
	}

	scenes := make([]scene, 0, len(analysis.Scenes))
	for _, s := range analysis.Scenes {
		result := scene{Start: s.Start.Seconds(), Duration: s.Duration.Seconds(), Transition: s.Transition.String()}
		if s.Best >= 0 {
			sample := analysis.Samples[s.Best]
			result.Best = &best{
				Time:          sample.Time.Seconds(),
				Score:         sample.Stats.Score,
				Brightness:    sample.Stats.Brightness,
				Contrast:      sample.Stats.Contrast,
				Sharpness:     sample.Stats.Sharpness,
				Colourfulness: sample.Stats.Colourfulness,
			}
		}
		scenes = append(scenes, result)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(scenes)
}
