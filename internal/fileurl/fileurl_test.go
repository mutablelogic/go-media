package fileurl

import (
	"errors"
	"net/url"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
)

func TestProtocolPath(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"posix, RFC 8089 triple-slash", "file:///tmp/sample.mp3", "/tmp/sample.mp3"},
		{"posix, single-slash opaque-looking form", "file:/tmp/sample.mp3", "/tmp/sample.mp3"},
		{"windows, RFC 8089 triple-slash", "file:///D:/a/go-media/sample.mp3", "D:/a/go-media/sample.mp3"},
		{"windows, opaque form (no //)", "file:D:/a/go-media/sample.mp3", "D:/a/go-media/sample.mp3"},
		{"ordinary posix path isn't mistaken for a drive letter", "file:///foo/bar", "/foo/bar"},
		{"unc path preserves the host", "file://server/share/media.mp3", "//server/share/media.mp3"},
		{"explicit localhost authority is treated as local", "file://localhost/tmp/sample.mp3", "/tmp/sample.mp3"},
		{"localhost is case-insensitive", "file://LOCALHOST/tmp/sample.mp3", "/tmp/sample.mp3"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.url)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", tc.url, err)
			}
			if got := protocolPath(u); got != tc.want {
				t.Fatalf("protocolPath(%q) = %q, want %q", tc.url, got, tc.want)
			}
		})
	}
}

func TestParse(t *testing.T) {
	for name, want := range map[string]string{
		"a b%20#1.mp4":             "a b%20#1.mp4",
		"file:/tmp/take#2.mp4":     "file:/tmp/take#2.mp4",
		"file:/tmp/100%.mp4":       "file:/tmp/100%.mp4",
		"file:out%20a.mp4":         "file:out%20a.mp4",
		"FILE:C:/a%20b.mp4":        "file:C:/a%20b.mp4",
		"file:///tmp/a%20b%23.mp4": "file:/tmp/a b#.mp4",
		"file:///C:/a%20b.mp4":     "file:C:/a b.mp4",
		"file://server/a%20b.mp4":  "file://server/a b.mp4",
		"rtmp://host/live?a=1#b":   "rtmp://host/live?a=1#b",
		"file:":                    "file:",
		"":                         "",
	} {
		if got, err := Parse(name); err != nil || got != want {
			t.Errorf("Parse(%q) = %q, %v, want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"file:///a#b", "file:///a?b", "file:///a#", "file:///a?", "file:///%zz"} {
		if got, err := Parse(name); !errors.Is(err, gomedia.ErrBadParameter) {
			t.Errorf("Parse(%q) = %q, %v, want a bad parameter", name, got, err)
		}
	}
}
