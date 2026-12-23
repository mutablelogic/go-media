package reader

import (
	"errors"
	"io"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

type io_callback struct {
	r   io.Reader
	err error // The first error reading r, other than io.EOF
}

////////////////////////////////////////////////////////////////////////////////
// CONSTANTS

const (
	ioBufferSize = 4096

	// maxEmptyReads is how many reads in a row may return nothing and no
	// error before the reader is taken to be stuck, as bufio does
	maxEmptyReads = 100
)

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - Reader

// Reader reads into buf. The end of the reader is the end of the stream,
// but any other error is an I/O error, which stops FFmpeg, and is kept, so
// the reader's error is returned rather than FFmpeg's. A read which returns
// nothing, and no error, is tried again, as FFmpeg takes it as the end.
func (r *io_callback) Reader(buf []byte) int {
	if r.err != nil {
		return ff.AVERROR_EIO
	}
	for range maxEmptyReads {
		n, err := r.r.Read(buf)
		if err != nil && !errors.Is(err, io.EOF) {
			r.err = err
		}
		switch {
		case n > 0:
			return n
		case r.err != nil:
			return ff.AVERROR_EIO
		case err != nil:
			return ff.AVERROR_EOF
		}
	}
	r.err = io.ErrNoProgress
	return ff.AVERROR_EIO
}

// Err returns the first error reading, other than io.EOF, or nil
func (r *io_callback) Err() error {
	if r == nil {
		return nil
	}
	return r.err
}

// readErr returns the reader's error, when it has one, as FFmpeg's error,
// err, is the result of it
func (r *io_callback) readErr(err error) error {
	if rerr := r.Err(); rerr != nil {
		return rerr
	}
	return err
}

func (r *io_callback) Seeker(offset int64, whence int) int64 {
	whence = whence & ^ff.AVSEEK_FORCE
	seeker, ok := r.r.(io.ReadSeeker)
	if !ok {
		return -1
	}
	if whence == ff.AVSEEK_SIZE {
		current, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return -1
		}
		size, err := seeker.Seek(0, io.SeekEnd)
		if err != nil {
			return -1
		}
		if _, err := seeker.Seek(current, io.SeekStart); err != nil {
			return -1
		}
		return size
	}
	switch whence {
	case io.SeekStart, io.SeekCurrent, io.SeekEnd:
		n, err := seeker.Seek(offset, whence)
		if err != nil {
			return -1
		}
		return n
	}
	return -1
}

func (r *io_callback) Writer([]byte) int {
	return ff.AVERROR_EOF
}
