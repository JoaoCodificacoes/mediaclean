package clean

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
)

// maxProfileBytes bounds the inflated size of a PNG colour profile.
const maxProfileBytes = 16 << 20

// scrubPNGProfile scrubs an iCCP chunk body: profile name, a zero byte, the
// compression method (0 = zlib), then the zlib stream. The profile name is kept.
func scrubPNGProfile(j *job, body []byte) ([]byte, bool) {
	i := bytes.IndexByte(body, 0)
	if i < 1 || i+2 > len(body) || body[i+1] != 0 {
		return nil, false
	}
	zr, err := zlib.NewReader(bytes.NewReader(body[i+2:]))
	if err != nil {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(zr, maxProfileBytes+1))
	if j.reuse(int64(len(raw))) != nil || err != nil || len(raw) > maxProfileBytes {
		return nil, false
	}
	scrubbed, ok := scrubICC(j, raw)
	if !ok {
		return nil, false
	}
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(scrubbed); err != nil {
		return nil, false
	}
	if err := zw.Close(); err != nil {
		return nil, false
	}
	out := append([]byte(nil), body[:i+2]...)
	return append(out, buf.Bytes()...), true
}

// iccDropTags are the tag signatures removed from a colour profile. They hold
// text that names the device maker and copyright holder. The colour transform
// tags are never removed, so the picture's colours do not change.
var iccDropTags = map[string]string{
	"dmnd": "device manufacturer description",
	"dmdd": "device model description",
	"cprt": "profile copyright text",
}

// scrubICC removes the identifying fields from an ICC profile and rebuilds the
// tag table with the remaining tags. The header's date, device manufacturer,
// model, attributes, creator and profile ID are zeroed (the ICC spec allows
// zero for "not given"). The data blocks of kept tags are copied with their
// lengths unchanged. ok is false when the profile cannot be parsed; the caller
// then drops it rather than keep bytes it cannot check.
func scrubICC(j *job, p []byte) ([]byte, bool) {
	if len(p) < 132 {
		return nil, false
	}
	size := int(binary.BigEndian.Uint32(p[0:4]))
	if size < 132 || size > len(p) {
		return nil, false
	}
	p = p[:size]
	count := int(be32(p, 128))
	if count < 0 || count > (size-132)/12 {
		return nil, false
	}
	type tagRef struct {
		sig       string
		off, size int
	}
	var kept []tagRef
	type block struct{ off, size int }
	var blocks []block
	seen := map[block]int{}
	for i := 0; i < count; i++ {
		e := 132 + 12*i
		sig := string(p[e : e+4])
		off := int(be32(p, e+4))
		n := int(be32(p, e+8))
		if off < 132 || n < 0 || off > size || n > size-off {
			return nil, false
		}
		if reason, drop := iccDropTags[sig]; drop {
			j.remove(KindDevice, "ICC "+reason, 1)
			continue
		}
		kept = append(kept, tagRef{sig, off, n})
		b := block{off, n}
		if _, ok := seen[b]; !ok {
			seen[b] = 0
			blocks = append(blocks, b)
		}
	}
	// Data blocks keep their original order; shared blocks are written once.
	dataStart := 132 + 12*len(kept)
	newOff := map[block]int{}
	total := dataStart
	for _, b := range blocks {
		newOff[b] = total
		total += (b.size + 3) &^ 3
	}
	// Blocks that overlap in part are not found in real profiles. Each one would be
	// copied in full, so thousands of them turn a small profile into gigabytes.
	if total > 2*size+4*len(blocks) || j.reuse(int64(total)) != nil {
		return nil, false
	}
	out := make([]byte, total)
	copy(out, p[:128])
	binary.BigEndian.PutUint32(out[0:4], uint32(total))
	zeroHeader(j, out)
	binary.BigEndian.PutUint32(out[128:132], uint32(len(kept)))
	for i, t := range kept {
		e := 132 + 12*i
		copy(out[e:e+4], t.sig)
		binary.BigEndian.PutUint32(out[e+4:], uint32(newOff[block{t.off, t.size}]))
		binary.BigEndian.PutUint32(out[e+8:], uint32(t.size))
	}
	for _, b := range blocks {
		copy(out[newOff[b]:], p[b.off:b.off+b.size])
	}
	return out, true
}

// zeroHeader clears the header fields that identify the device or the author
// and reports the ones that held a value.
func zeroHeader(j *job, h []byte) {
	fields := []struct {
		from, to int
		kind     Kind
		what     string
	}{
		{24, 36, KindDates, "ICC profile creation date"},
		{48, 64, KindDevice, "ICC device manufacturer, model and attributes"},
		{80, 100, KindProvenance, "ICC profile creator and profile ID"},
	}
	for _, f := range fields {
		nonzero := false
		for i := f.from; i < f.to; i++ {
			if h[i] != 0 {
				nonzero = true
			}
			h[i] = 0
		}
		if nonzero {
			j.remove(f.kind, f.what, 1)
		}
	}
}
