// graph-json runs a graph which is stored as JSON, such as sound.json, with a
// file for each of its sources and targets. With -check, it prints why the graph
// can't run, or the format of each link, as JSON.
//
//	graph-json [-check] <graph.json> <node>=<file>...
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"

	// Packages
	file "github.com/mutablelogic/go-media/examples/internal/file"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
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
	check := flag.Bool("check", false, "only check the graph")
	flag.Parse()
	if flag.NArg() < 1 {
		return errors.New("usage: graph-json [-check] <graph.json> <node>=<file>...")
	}
	data, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		return err
	}
	var stored schema.Graph
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	if err := stored.Validate(); err != nil {
		return err
	}
	files := make(map[string]string)
	for _, arg := range flag.Args()[1:] {
		name, path, found := strings.Cut(arg, "=")
		if !found {
			return fmt.Errorf("%q isn't <node>=<file>", arg)
		}
		files[name] = path
	}

	// A target can't be the file of a source
	var inputs []string
	for _, node := range stored.Nodes {
		if path, exists := files[node.Name]; exists && node.Type == schema.NodeSource {
			inputs = append(inputs, path)
		}
	}
	for _, node := range stored.Nodes {
		if path, exists := files[node.Name]; exists && node.Type == schema.NodeTarget {
			if err := file.Same(path, inputs...); err != nil {
				return err
			}
		}
	}

	// The JSON has the names of the sources and targets, whose files are added
	// first, then its filters and links
	g := graph.New()
	defer g.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	for _, node := range stored.Nodes {
		if node.Type == schema.NodeFilter {
			continue
		}
		path, exists := files[node.Name]
		if !exists {
			return fmt.Errorf("the %s %q needs a file", node.Type, node.Name)
		}
		if err := add(ctx, g, node, path); err != nil {
			return err
		}
	}
	if err := g.Import(&stored); err != nil {
		return err
	}
	if *check {
		validation, err := g.Validate()
		if validation == nil {
			return err
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return errors.Join(encoder.Encode(validation), err)
	}

	return g.Run(ctx)
}

// add adds a file to the graph, which closes it, to read or to write
func add(ctx context.Context, g *graph.Graph, node *schema.Node, path string) error {
	if node.Type == schema.NodeSource {
		r, err := reader.Open(ctx, path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if _, err := g.AddSource(node.Name, r); err != nil {
			return errors.Join(err, r.Close())
		}
		return nil
	}
	output, err := profile.OutputForFile(path)
	if err != nil {
		return err
	}
	w, err := writer.Create(ctx, path, output)
	if err != nil {
		return err
	}
	if _, err := g.AddTarget(node.Name, w); err != nil {
		return errors.Join(err, w.Close())
	}
	return nil
}
