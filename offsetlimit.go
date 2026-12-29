package media

////////////////////////////////////////////////////////////////////////////////
// TYPES

// OffsetLimit is the page of a list to return
type OffsetLimit struct {
	Offset uint64  `json:"offset,omitempty" help:"Offset within the result set" jsonschema:"Offset for pagination" example:"0"`
	Limit  *uint64 `json:"limit,omitempty" help:"Number of items to return" jsonschema:"Limit for pagination" example:"100"`
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Clamp reduces the limit, if there's one, to the number of items there are
// after the offset
func (r *OffsetLimit) Clamp(total uint64) {
	if r.Limit != nil {
		*r.Limit = min(*r.Limit, total-min(r.Offset, total))
	}
}
