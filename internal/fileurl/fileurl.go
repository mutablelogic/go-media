// Package fileurl returns what FFmpeg opens for a path or URL
package fileurl

import (
	"net/url"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
)

// Parse returns what FFmpeg opens for a path or URL. FFmpeg takes all of what
// follows "file:" as a path, so a "file://" URL, which is decoded, is returned as
// the path it's for: "file:///C:/a%20b.mp4" is "file:C:/a b.mp4". It can't have a
// query or fragment: "?" and "#" in a name are "%3F" and "%23".
//
// Anything else is returned as it is, such as a path, "file:a#1.mp4", or a
// network URL.
func Parse(name string) (string, error) {
	const scheme = "file:"
	if len(name) < len(scheme) || !strings.EqualFold(name[:len(scheme)], scheme) {
		return name, nil
	}

	// FFmpeg only knows it in lower case
	path := name[len(scheme):]
	if !strings.HasPrefix(path, "//") {
		return scheme + path, nil
	}
	if strings.ContainsAny(path, "?#") {
		return "", gomedia.ErrBadParameter.Withf(`%q has a query or fragment: "?" is "%%3F" and "#" is "%%23" in a file's name`, name)
	}
	u, err := url.Parse(name)
	if err != nil {
		return "", gomedia.ErrBadParameter.Withf("%v", err)
	}
	return scheme + protocolPath(u), nil
}

// protocolPath returns the raw filesystem path to hand to FFmpeg's file
// protocol, from a parsed "file" scheme URL. FFmpeg's file protocol only
// strips the literal "file:" prefix (libavformat/file.c: av_strstart(url,
// "file:", &url)) - it does no further URI parsing at all, so whatever
// follows the colon must already be a usable OS path.
//
// RFC 8089's standard form for a local Windows path, file:///C:/dir/file
// (an empty authority, then a path that still carries the leading "/"
// before the drive letter), parses in Go to Path="/C:/dir/file" - passed
// straight through, that leading slash makes it an invalid Windows path
// ("No such file or directory"), so it's stripped here when present.
//
// A non-empty, non-"localhost" Host is a UNC path, file://server/share/file
// (Host="server", Path="/share/file") - FFmpeg's file protocol expects this
// reassembled as "//server/share/file", so the host is preserved rather
// than silently dropped.
//
// The opaque form some callers may already send directly (file:C:/dir/file
// or file:/tmp/file, no "//") bypasses all of this: u.Opaque already holds
// exactly the right string.
func protocolPath(u *url.URL) string {
	if u.Opaque != "" {
		return u.Opaque
	}

	p := u.Path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' && isASCIILetter(p[1]) {
		p = p[1:]
	}

	if host := u.Host; host != "" && !strings.EqualFold(host, "localhost") {
		return "//" + host + p
	}

	return p
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
