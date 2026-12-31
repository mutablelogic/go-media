package reader

import (
	"mime"
	"path"
	"slices"
	"strings"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// Attachment is a file which is inside another, such as a font for its subtitles
type Attachment struct {
	Name     string // Such as "arial.ttf", or empty
	MimeType string // Such as "font/ttf", or empty
	Data     []byte
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Attachments returns copies of the files which are attached, which Matroska files can
// have. Artwork isn't one of them: Metadata returns it.
func (r *Reader) Attachments() []Attachment {
	if r.input == nil {
		return nil
	}
	var result []Attachment
	for _, stream := range r.input.Streams() {
		par := stream.CodecPar()
		if par.CodecType() != ff.AVMEDIA_TYPE_ATTACHMENT {
			continue
		}
		attachment := Attachment{Data: par.ExtraData()}
		for _, entry := range ff.AVUtil_dict_entries(stream.Metadata()) {
			switch strings.ToLower(entry.Key()) {
			case "filename":
				attachment.Name = entry.Value()
			case "mimetype":
				attachment.MimeType = entry.Value()
			}
		}
		result = append(result, attachment)
	}
	return result
}

// IsFont returns whether it's a font, from its type, or its name when that doesn't say
func (a Attachment) IsFont() bool {
	kind, _, err := mime.ParseMediaType(a.MimeType)
	if err != nil {
		kind = ""
	}
	if strings.Contains(kind, "font") || strings.Contains(kind, "truetype") || strings.Contains(kind, "opentype") {
		return true
	}
	return slices.Contains([]string{".ttf", ".otf", ".ttc", ".otc"}, strings.ToLower(path.Ext(a.Name)))
}
