package clean

import (
	"fmt"
	"sort"
)

// span is a byte range [off, off+n) of the input file.
type span struct {
	off uint64
	n   uint64
}

// end returns the offset just past the span, and false when it would overflow.
func (s span) end() (uint64, bool) {
	if s.n > ^uint64(0)-s.off {
		return 0, false
	}
	return s.off + s.n, true
}

// contains reports whether the byte range [off, off+n) lies inside s.
func (s span) contains(off, n uint64) bool {
	e, ok := s.end()
	if !ok {
		return false
	}
	if off < s.off || off > e {
		return false
	}
	return n <= e-off
}

// planPayload lays the chunks of the kept tracks out in one new media-data
// payload. Tracks are taken in the order given; within a track, chunks keep
// their order. Each chunk is copied whole, so every chunk's bytes appear in the
// new payload exactly as they were in the input.
//
// It returns the offset of each chunk relative to the start of the new payload,
// and the total payload length. A chunk must lie wholly inside one of the input
// media-data payloads; otherwise the file is malformed. Bytes that no kept chunk
// refers to are not copied at all.
func planPayload(tracks [][]chunkRef, mdats []span) ([][]uint64, uint64, error) {
	rel := make([][]uint64, len(tracks))
	var total uint64
	for i, chunks := range tracks {
		rel[i] = make([]uint64, len(chunks))
		for k, c := range chunks {
			if !insideOne(mdats, c) {
				return nil, 0, fmt.Errorf("%w: chunk lies outside media data", ErrMalformed)
			}
			rel[i][k] = total
			if total > ^uint64(0)-c.size {
				return nil, 0, fmt.Errorf("%w: media data size overflows", ErrLimit)
			}
			total += c.size
		}
	}
	return rel, total, nil
}

// insideOne reports whether chunk c lies wholly inside one media-data span.
func insideOne(mdats []span, c chunkRef) bool {
	for _, m := range mdats {
		if m.contains(c.off, c.size) {
			return true
		}
	}
	return false
}

// referencedBytes returns how many bytes of the media-data spans are covered by
// at least one kept chunk. Overlapping chunks are counted once. The difference
// from the total payload is media data that nothing refers to, which the
// cleaner drops and reports.
func referencedBytes(tracks [][]chunkRef, mdats []span) uint64 {
	var ivs []span
	for _, chunks := range tracks {
		for _, c := range chunks {
			if c.size > 0 {
				ivs = append(ivs, span{off: c.off, n: c.size})
			}
		}
	}
	sort.Slice(ivs, func(a, b int) bool { return ivs[a].off < ivs[b].off })
	var covered uint64
	var curEnd uint64
	started := false
	for _, iv := range ivs {
		e, _ := iv.end()
		if !started || iv.off > curEnd {
			covered += e - iv.off
			curEnd = e
			started = true
			continue
		}
		if e > curEnd {
			covered += e - curEnd
			curEnd = e
		}
	}
	// planPayload has already checked that every chunk lies inside a media-data
	// span, so the covered bytes are media data bytes.
	return covered
}

// mdatTotal returns the total payload length of the media-data spans.
func mdatTotal(mdats []span) uint64 {
	var t uint64
	for _, m := range mdats {
		t += m.n
	}
	return t
}
