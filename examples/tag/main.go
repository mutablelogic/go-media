// tag sets the tags or artwork of a file, or removes a tag which has no value.
// Audio and video are copied as they are, to a new file, which replaces the
// original by being renamed once it's complete.
//
// Which tags a file can have depends on its format. When one isn't there in the
// new file, including those it had, the original is left as it was.
//
//	tag [-artwork cover.jpg] <file> [<key>=<value>...]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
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
	artwork := flag.String("artwork", "", "JPEG or PNG which replaces the artwork")
	flag.Parse()
	if flag.NArg() < 1 || (flag.NArg() == 1 && *artwork == "") {
		return errors.New("usage: tag [-artwork cover.jpg] <file> [<key>=<value>...]")
	}

	// The tags and artwork to set
	var tags, art []gomedia.Metadata
	for _, arg := range flag.Args()[1:] {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || key == "" {
			return fmt.Errorf("%q isn't <key>=<value>", arg)
		}
		tags = append(tags, gomedia.NewMetadata(key, value))
	}
	if *artwork != "" {
		data, err := os.ReadFile(*artwork)
		if err != nil {
			return err
		}
		art = append(art, gomedia.NewMetadata(gomedia.MetaArtwork, data))
	}

	// When it's a link, replace the file, rather than the link
	path, err := filepath.EvalSymlinks(flag.Arg(0))
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	// The new file is in the same folder, as renaming doesn't move a file to
	// another disk, and has the same extension, which its format is from
	f, err := os.CreateTemp(filepath.Dir(path), ".tag-*"+filepath.Ext(path))
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp) // It isn't there once it's renamed
	if err := f.Close(); err != nil {
		return err
	}
	ctx := context.Background()
	want, err := write(ctx, path, temp, tags, art)
	if err != nil {
		return err
	}
	if err := check(ctx, temp, want); err != nil {
		return err
	}
	if err := os.Chmod(temp, info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// write copies a file, with tags and artwork in place of its own, and returns the
// tags which the new file is to have
func write(ctx context.Context, from, to string, tags, artwork []gomedia.Metadata) ([]gomedia.Metadata, error) {
	r, err := reader.Open(ctx, from)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	output, err := profile.OutputForFile(to)
	if err != nil {
		return nil, err
	}

	// Keep the other tags, and the artwork when there's none to replace it. A
	// tag without a value isn't written
	keep := slices.DeleteFunc(r.Metadata(), func(m gomedia.Metadata) bool {
		return slices.ContainsFunc(tags, func(tag gomedia.Metadata) bool {
			return strings.EqualFold(tag.Key(), m.Key())
		})
	})
	if len(artwork) == 0 {
		artwork = r.Metadata(gomedia.MetaArtwork)
	}
	if len(artwork) > 0 && !output.SupportsArtwork() {
		return nil, fmt.Errorf("can't write artwork to %s", output.Format)
	}
	opts := []writer.Opt{
		writer.WithMetadata(keep...),
		writer.WithMetadata(tags...),
		writer.WithMetadata(artwork...),
		writer.WithMetadata(r.Metadata(gomedia.MetaChapter)...),
	}

	// Copy every stream. It's an error when the format can't have one, so
	// nothing is lost from the file which is replaced
	for index, stream := range r.Streams() {
		opts = append(opts, writer.WithProfile(index, stream))
	}
	w, err := writer.Create(ctx, to, output, opts...)
	if err != nil {
		return nil, err
	}
	return append(keep, tags...), errors.Join(r.Decode(ctx, w.WritePacket, nil), w.Close())
}

// written are the tags which FFmpeg writes itself, whatever they were
var written = []string{"encoder", "major_brand", "minor_version", "compatible_brands"}

// check returns an error when a file doesn't have the tags
func check(ctx context.Context, path string, tags []gomedia.Metadata) error {
	r, err := reader.Open(ctx, path)
	if err != nil {
		return err
	}
	defer r.Close()
	got := make(map[string]string)
	for _, tag := range r.Metadata() {
		got[strings.ToLower(tag.Key())] = tag.Value()
	}
	for _, tag := range tags {
		if slices.Contains(written, strings.ToLower(tag.Key())) {
			continue
		}
		if value := got[strings.ToLower(tag.Key())]; value != tag.Value() {
			return fmt.Errorf("%s files can't have the tag %s=%q: it's %q", filepath.Ext(path), tag.Key(), tag.Value(), value)
		}
	}
	return nil
}
