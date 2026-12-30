// artwork saves the cover art which is embedded in a file, as it's stored.
//
//	artwork <file> <folder>
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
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
	if len(os.Args) != 3 {
		return fmt.Errorf("usage: artwork <file> <folder>")
	}
	r, err := reader.Open(os.Args[1])
	if err != nil {
		return err
	}
	defer r.Close()

	artwork := r.Metadata(gomedia.MetaArtwork)
	if len(artwork) == 0 {
		return fmt.Errorf("%s has no artwork", os.Args[1])
	}
	if err := os.MkdirAll(os.Args[2], 0o755); err != nil {
		return err
	}
	for i, art := range artwork {
		// The value is the type, such as "image/jpeg"
		ext, ok := strings.CutPrefix(art.Value(), "image/")
		if !ok {
			ext = "bin"
		}
		path := filepath.Join(os.Args[2], fmt.Sprintf("artwork-%d.%s", i+1, ext))
		if err := os.WriteFile(path, art.Bytes(), 0o644); err != nil {
			return err
		}
		fmt.Println(path)
	}
	return nil
}
