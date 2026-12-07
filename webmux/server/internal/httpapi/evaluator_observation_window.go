package httpapi

// Cursors belong to one evaluator owner and are advanced under Engine's Tick
// gate, once per actual candidate read. Unavailable candidates still advance;
// a slow source or a full window cannot permanently hide later sessions.
func observationIndex(position map[string]uint64, source string, count int) int {
	index := int(position[source] % uint64(count))
	position[source]++
	return index
}
