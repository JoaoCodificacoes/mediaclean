package mediaclean

import "encoding/binary"

// stscRun is one stsc entry: chunks from first on hold spc samples each.
type stscRun struct {
	first, spc uint64
}

// findSampleSizes returns the single stsz or stz2 box. Both describe the same
// thing, so a table with both is refused rather than guessed at.
func findSampleSizes(kids []box) (box, error) {
	var found []box
	for _, k := range kids {
		if k.typ == "stsz" || k.typ == "stz2" {
			found = append(found, k)
		}
	}
	if len(found) != 1 {
		return box{}, badType()
	}
	return found[0], nil
}

// readSampleSizes returns the size of every sample. Counts come from the file,
// so each one is capped and checked against the payload before allocating.
func readSampleSizes(kids []box) ([]uint64, error) {
	b, err := findSampleSizes(kids)
	if err != nil {
		return nil, err
	}
	if b.typ == "stz2" {
		return readStz2(b.body)
	}
	return readStsz(b.body)
}

// readStsz reads an stsz payload: a fixed size, or one size per sample.
func readStsz(body []byte) ([]uint64, error) {
	if len(body) < 12 {
		return nil, badType()
	}
	fixed := uint64(binary.BigEndian.Uint32(body[4:8]))
	count := uint64(binary.BigEndian.Uint32(body[8:12]))
	if count > maxSamples {
		return nil, badType()
	}
	if fixed != 0 {
		sizes := make([]uint64, count)
		for i := range sizes {
			sizes[i] = fixed
		}
		return sizes, nil
	}
	if uint64(len(body)-12) < 4*count {
		return nil, badType()
	}
	sizes := make([]uint64, count)
	for i := range sizes {
		sizes[i] = uint64(binary.BigEndian.Uint32(body[12+4*i:]))
	}
	return sizes, nil
}

// readStz2 reads a compact stz2 payload, whose entries are 4, 8 or 16 bits.
func readStz2(body []byte) ([]uint64, error) {
	if len(body) < 12 {
		return nil, badType()
	}
	field := body[7]
	count := uint64(binary.BigEndian.Uint32(body[8:12]))
	if count > maxSamples {
		return nil, badType()
	}
	payload := body[12:]
	var sizes []uint64
	switch field {
	case 4:
		if uint64(len(payload)) < (count+1)/2 {
			return nil, badType()
		}
		sizes = make([]uint64, count)
		for i := range sizes {
			b := payload[i/2]
			if i%2 == 0 {
				sizes[i] = uint64(b >> 4)
			} else {
				sizes[i] = uint64(b & 0x0F)
			}
		}
	case 8:
		if uint64(len(payload)) < count {
			return nil, badType()
		}
		sizes = make([]uint64, count)
		for i := range sizes {
			sizes[i] = uint64(payload[i])
		}
	case 16:
		if uint64(len(payload)) < 2*count {
			return nil, badType()
		}
		sizes = make([]uint64, count)
		for i := range sizes {
			sizes[i] = uint64(binary.BigEndian.Uint16(payload[2*i:]))
		}
	default:
		return nil, badType()
	}
	return sizes, nil
}

// readChunkOffsets returns the file offset of every chunk, from stco (32-bit)
// or co64 (64-bit). Exactly one of the two must be present.
func readChunkOffsets(kids []box) ([]uint64, error) {
	var stco, co64 int
	var b box
	for _, k := range kids {
		switch k.typ {
		case "stco":
			stco++
			b = k
		case "co64":
			co64++
			b = k
		}
	}
	if stco+co64 != 1 {
		return nil, badType()
	}
	width := 4
	if b.typ == "co64" {
		width = 8
	}
	if len(b.body) < 8 {
		return nil, badType()
	}
	count := uint64(binary.BigEndian.Uint32(b.body[4:8]))
	if count > maxSamples || uint64(len(b.body)-8) < uint64(width)*count {
		return nil, badType()
	}
	out := make([]uint64, count)
	for i := range out {
		p := b.body[8+width*i:]
		if width == 4 {
			out[i] = uint64(binary.BigEndian.Uint32(p))
		} else {
			out[i] = binary.BigEndian.Uint64(p)
		}
	}
	return out, nil
}

// readStts returns the track's length in ticks: the sum of its sample
// durations. The table must cover exactly the track's samples.
func readStts(kids []box, samples uint64) (uint64, error) {
	stts, err := findOne(kids, "stts")
	if err != nil {
		return 0, err
	}
	body := stts.body
	if len(body) < 8 {
		return 0, badType()
	}
	count := uint64(binary.BigEndian.Uint32(body[4:8]))
	if count > maxSamples || uint64(len(body)-8) < 8*count {
		return 0, badType()
	}
	// Neither sum can overflow: at most 2^16 entries of 2^32, and n is bounded
	// by samples (2^16) before it multiplies a 32-bit duration.
	var n, ticks uint64
	for i := range int(count) {
		p := body[8+8*i:]
		k := uint64(binary.BigEndian.Uint32(p))
		if n += k; n > samples {
			return 0, badType()
		}
		ticks += k * uint64(binary.BigEndian.Uint32(p[4:]))
	}
	if n != samples {
		return 0, badType()
	}
	return ticks, nil
}

// readStsc reads the sample-to-chunk runs. The first run must start at chunk
// 1 and the runs must be in increasing order, so each chunk maps to one run.
func readStsc(kids []box) ([]stscRun, error) {
	stsc, err := findOne(kids, "stsc")
	if err != nil {
		return nil, err
	}
	body := stsc.body
	if len(body) < 8 {
		return nil, badType()
	}
	count := uint64(binary.BigEndian.Uint32(body[4:8]))
	if count > maxSamples || uint64(len(body)-8) < 12*count {
		return nil, badType()
	}
	runs := make([]stscRun, count)
	for i := range runs {
		p := body[8+12*i:]
		runs[i] = stscRun{
			first: uint64(binary.BigEndian.Uint32(p[0:4])),
			spc:   uint64(binary.BigEndian.Uint32(p[4:8])),
		}
		if runs[i].spc == 0 || (i == 0 && runs[i].first != 1) || (i > 0 && runs[i].first <= runs[i-1].first) {
			return nil, badType()
		}
	}
	return runs, nil
}

// chunkSpans derives each chunk's byte range from the sample sizes and the
// run table. A chunk is the contiguous bytes of its samples, so its range is
// the sum of their sizes. Every sample must be used exactly once.
func chunkSpans(sizes, offsets []uint64, runs []stscRun) ([]span, error) {
	if len(offsets) == 0 {
		if len(sizes) != 0 {
			return nil, badType()
		}
		return nil, nil
	}
	if len(runs) == 0 {
		return nil, badType()
	}
	spans := make([]span, 0, len(offsets))
	next := 0 // next sample index
	run := 0
	for c := range offsets {
		for run+1 < len(runs) && runs[run+1].first <= uint64(c+1) {
			run++
		}
		spc := runs[run].spc
		if uint64(next)+spc > uint64(len(sizes)) {
			return nil, badType()
		}
		var length uint64
		for _, s := range sizes[next : next+int(spc)] {
			var ok bool
			if length, ok = addU64(length, s); !ok {
				return nil, badType()
			}
		}
		if length == 0 {
			return nil, badType()
		}
		spans = append(spans, span{off: offsets[c], n: length})
		next += int(spc)
	}
	if next != len(sizes) {
		return nil, badType()
	}
	return spans, nil
}
