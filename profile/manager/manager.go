package manager

import (
	"context"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Profile lists the codecs, formats and devices which profiles are made from
type Profile struct {
	opt
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// New creates a new profile manager
func New(ctx context.Context, opts ...Opt) (*Profile, error) {
	self := new(Profile)
	if err := self.apply(opts); err != nil {
		return nil, err
	}
	return self, nil
}
