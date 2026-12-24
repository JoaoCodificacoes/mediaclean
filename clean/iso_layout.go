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
func planPayload(j *job, tracks [][]chunkRef, mdats []span) ([][]uint64, uint64, error) {
	rel := make([][]uint64, len(tracks))
	var total uint64
	for i, chunks := range tracks {
		rel[i] = make([]uint64, len(chunks))
		for k, c := range chunks {
			if _, ok := spanWith(mdats, c); !ok {
				return nil, 0, fmt.Errorf("%w: chunk lies outside media data", ErrMalformed)
			}
			rel[i][k] = total
			if total > ^uint64(0)-c.size {
				return nil, 0, fmt.Errorf("%w: media data size overflows", ErrLimit)
			}
			total += c.size
			// Chunks can overlap, and each is copied whole.
			if err := j.reuse(int64(c.size)); err != nil {
				return nil, 0, err
			}
		}
	}
	return rel, total, nil
}

// spanWith returns the index of the media-data span that chunk c lies wholly inside.
// The spans are in file order and do not overlap, so a binary search finds it: a file
// can have tens of thousands of spans and of chunks.
func spanWith(mdats []span, c chunkRef) (int, bool) {
	i := sort.Search(len(mdats), func(i int) bool { return mdats[i].off > c.off }) - 1
	if i >= 0 && mdats[i].contains(c.off, c.size) {
		return i, true
	}
	return 0, false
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
