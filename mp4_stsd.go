package mediaclean

import "encoding/binary"

// Lengths of the fixed fields of a sample entry, box header included.
const (
	videoEntryLen = 86
	audioEntryLen = 36
)

// keptEntryTypes are the boxes kept inside a sample entry: the decoder setup,
// and for video the pixel shape and colours. All are short and defined.
var keptEntryTypes = map[string]bool{
	"avcC": true, "esds": true, "pasp": true, "colr": true, "clap": true, "btrt": true,
}

// rebuildStsd checks that a track has exactly one sample entry, H.264 (avc1 or
// avc3) for video or AAC (mp4a) for audio, and returns the box to store:
// the same entry without unknown child boxes and without the encoder name.
func rebuildStsd(r *boxReader, stsd box, handler string) ([]byte, error) {
	if len(stsd.body) < 8 || binary.BigEndian.Uint32(stsd.body[4:8]) != 1 {
		return nil, badType()
	}
	entries, err := r.read(stsd.body[8:], stsd.bodyOff()+8, 6)
	if err != nil {
		return nil, err
	}
	if len(entries) != 1 {
		return nil, badType()
	}
	e := entries[0]
	fixedLen, setup := audioEntryLen, "esds"
	switch {
	case handler == "vide" && (e.typ == "avc1" || e.typ == "avc3"):
		fixedLen, setup = videoEntryLen, "avcC"
	case handler == "soun" && e.typ == "mp4a":
	default:
		return nil, badType() // HEVC, text, timecode and so on
	}
	if e.hdr != 8 || len(e.raw) < fixedLen {
		return nil, badType()
	}
	fixed := append([]byte(nil), e.raw[8:fixedLen]...)
	if handler == "vide" {
		w, h := binary.BigEndian.Uint16(fixed[24:]), binary.BigEndian.Uint16(fixed[26:])
		if int(w) > r.lim.ClipDim || int(h) > r.lim.ClipDim {
			return nil, refuse(ReasonTooManyPixels)
		}
		clear(fixed[42:74]) // compressorname: free text, often the camera's name
	} else if binary.BigEndian.Uint16(fixed[8:]) != 0 {
		return nil, badType() // QuickTime sound description, not MP4
	}
	kids, err := r.read(e.raw[fixedLen:], e.off+uint64(fixedLen), 7)
	if err != nil {
		return nil, err
	}
	if _, err := findOne(kids, setup); err != nil {
		return nil, err
	}
	w := &boxWriter{}
	parts := [][]byte{fixed}
	for _, k := range kids {
		if keptEntryTypes[k.typ] {
			parts = append(parts, k.raw)
		}
	}
	out := w.box("stsd", stsd.body[:8], w.box(e.typ, parts...))
	return out, w.err
}
