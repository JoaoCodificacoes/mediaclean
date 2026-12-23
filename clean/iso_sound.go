package clean

import (
	"encoding/binary"
	"fmt"
)

// pcmSampleEntries are the sample entry types of uncompressed audio. In a
// QuickTime version 1 or 2 description the sample size of PCM depends on fields
// the stsz table does not carry, so those tracks are refused. Compressed audio
// (AAC, ALAC, ...) has real packet sizes in stsz and is cleaned.
var pcmSampleEntries = map[string]bool{
	"lpcm": true, "twos": true, "sowt": true, "in24": true, "in32": true,
	"fl32": true, "fl64": true, "raw ": true, "alaw": true, "ulaw": true,
}

// soundWaveKeep lists the boxes kept inside a QuickTime wave box: the format
// name, endianness, and the MPEG-4 elementary stream descriptor that decoders
// need. Every other child is removed and reported.
//
// The eight zero bytes that end a wave box (a box with no type) are kept: they
// are the terminator QuickTime readers look for, and carry no data.
var soundWaveKeep = map[string]bool{
	"frma": true, "enda": true, "esds": true, "mp4a": true, "\x00\x00\x00\x00": true,
}

// soundChildStart returns where the child boxes of a sound sample entry begin.
// The entry's 36-byte base is followed by 16 bytes in version 1, and by a size
// field and the version 2 fields in version 2.
func soundChildStart(entry []byte) (int, error) {
	if len(entry) < 36 {
		return 0, fmt.Errorf("%w: short sound description", ErrMalformed)
	}
	switch be16mustOK(entry, 16) {
	case 1:
		if len(entry) < 52 {
			return 0, fmt.Errorf("%w: short version 1 sound description", ErrMalformed)
		}
		return 52, nil
	case 2:
		if len(entry) < 40 {
			return 0, fmt.Errorf("%w: short version 2 sound description", ErrMalformed)
		}
		size := int(be32(entry, 36))
		if size < 36 || 36+size > len(entry) {
			return 0, fmt.Errorf("%w: version 2 sound description size is wrong", ErrMalformed)
		}
		return 36 + size, nil
	}
	return 36, nil
}

// rebuildSoundEntry rewrites a QuickTime version 1 or 2 sound sample entry. The
// fixed fields are copied as they are; each child box is copied, except that a
// wave box is rebuilt with only the boxes in soundWaveKeep. The entry's size is
// updated to the new length.
func rebuildSoundEntry(j *job, entry []byte) ([]byte, error) {
	start, err := soundChildStart(entry)
	if err != nil {
		return nil, err
	}
	kids, err := parseBoxes(j, entry, start, len(entry), 1)
	if err != nil {
		return nil, err
	}
	if v := be16mustOK(entry, 16); v == 1 || v == 2 {
		j.keep(KindStructure, "QuickTime sound description version (compressed audio; sizes from stsz)", 1)
	}
	out := append([]byte(nil), entry[:start]...)
	for _, k := range kids {
		if k.typ != "wave" {
			out = append(out, entry[k.start:k.end]...)
			continue
		}
		wave, err := rebuildWave(j, entry, k)
		if err != nil {
			return nil, err
		}
		out = append(out, wave...)
	}
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	return out, nil
}

// rebuildWave writes a wave box with only the children in soundWaveKeep.
func rebuildWave(j *job, data []byte, wave isoBox) ([]byte, error) {
	kids, err := parseBoxes(j, data, wave.start+wave.hdr, wave.end, 2)
	if err != nil {
		return nil, err
	}
	var payload []byte
	for _, k := range kids {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if soundWaveKeep[k.typ] {
			payload = append(payload, data[k.start:k.end]...)
			continue
		}
		j.remove(KindUnknownBlock, "sound wave child "+k.typ, 1)
	}
	return appendBox(nil, "wave", payload), nil
}
