package writer

// Fixed returns whether a stream's encoder only takes frames from its own pool
func (e *Encoder) Fixed(streamID int) bool {
	s, exists := e.surfaces[streamID]
	return exists && s.fixed
}
