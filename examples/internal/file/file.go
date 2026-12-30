// Package file has what the examples share for the files they're given
package file

import (
	"fmt"
	"os"
	"strings"

	// Packages
	fileurl "github.com/mutablelogic/go-media/internal/fileurl"
)

// Same returns an error when the output is one of the inputs, which writing would
// destroy while it's still being read. Each is a path or URL.
func Same(output string, inputs ...string) error {
	out, err := os.Stat(path(output))
	if err != nil {
		return nil // It's a new file, or isn't one
	}
	for _, input := range inputs {
		if in, err := os.Stat(path(input)); err == nil && os.SameFile(in, out) {
			return fmt.Errorf("%s is the input too", output)
		}
	}
	return nil
}

// path returns the path of a file, which may be given as a "file:" URL
func path(name string) string {
	parsed, err := fileurl.Parse(name)
	if err != nil {
		return name
	}
	return strings.TrimPrefix(parsed, "file:")
}
