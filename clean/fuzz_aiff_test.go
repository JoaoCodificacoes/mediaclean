package clean

import (
	"encoding/binary"
	"testing"
)

// afMarker is one MARK entry: id, position, and a Pascal-string name padded to
// an even length.
func afMarker(id uint16, pos uint32, name string) []byte {
	b := binary.BigEndian.AppendUint16(nil, id)
	b = binary.BigEndian.AppendUint32(b, pos)
	b = append(b, byte(len(name)))
	b = append(b, name...)
	if (1+len(name))%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// afSeeds covers cleanAIFF: FORM AIFF with COMM and SSND, MARK (names), INST,
// CHAN, FVER, SKIP, COMT, NAME, AUTH, (c), ANNO, ID3, APPL, an unknown chunk,
// trailing bytes after the FORM, an AIFC with the NONE compression, and an AIFC
// with an unlisted compression (refused).
func afSeeds() [][]byte {
	common := aiffCommon("NONE")
	sound := iffPart("SSND", []byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8})
	mark := iffPart("MARK", append(binary.BigEndian.AppendUint16(nil, 2), append(afMarker(1, 0, "CANARY-AIFF-MARK"), afMarker(2, 2, "loopend")...)...))
	inst := iffPart("INST", []byte{60, 0, 0, 0, 0, 0, 127, 0, 0, 1, 0, 1, 0, 2, 0, 2, 0, 0, 0, 0})
	chan6 := iffPart("CHAN", []byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0, 0})
	fver := iffPart("FVER", binary.BigEndian.AppendUint32(nil, 0xA2805140))
	skip := iffPart("SKIP", []byte{0, 0, 0, 1})
	comt := iffPart("COMT", append(binary.BigEndian.AppendUint16(nil, 1), append(binary.BigEndian.AppendUint32(nil, 3600), append(binary.BigEndian.AppendUint16(nil, 0), append(binary.BigEndian.AppendUint16(nil, 17), []byte("CANARY-AIFF-COMT")...)...)...)...))
	name := iffPart("NAME", []byte("CANARY-AIFF-NAME"))
	auth := iffPart("AUTH", []byte("CANARY-AIFF-AUTH"))
	cpy := iffPart("(c) ", []byte("CANARY-AIFF-COPY"))
	anno := iffPart("ANNO", []byte("CANARY-AIFF-ANNO"))
	id3 := iffPart("ID3 ", []byte("ID3\x03\x00\x00\x00\x00\x00\x00CANARY-AIFF-ID3"))
	appl := iffPart("APPL", []byte("pdos\x00CANARY-AIFF-APPL"))
	unknown := iffPart("XYZW", []byte("CANARY-AIFF-UNKNOWN"))
	aifcCommon := aiffCommon("NONE")
	aifcFver := iffPart("FVER", binary.BigEndian.AppendUint32(nil, 0xA2805140))
	badComp := aiffCommon("CANA")
	return [][]byte{
		iffContainer("AIFF", common, sound),
		iffContainer("AIFF", common, mark, inst, chan6, fver, skip, sound),
		iffContainer("AIFF", common, comt, name, auth, cpy, anno, id3, appl, sound),
		iffContainer("AIFF", common, sound, unknown),
		append(iffContainer("AIFF", common, sound), []byte("CANARY-AIFF-TAIL")...),
		iffContainer("AIFC", aifcFver, aifcCommon, sound),
		iffContainer("AIFC", aifcFver, badComp, sound),
	}
}

func FuzzAIFF(f *testing.F) {
	for _, s := range afSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatAIFF)
		checkCanary(t, data, "CANARY-AIFF")
	})
}

func TestFuzzAIFFSeedsAccepted(t *testing.T) {
	seeds := afSeeds()
	// The unlisted AIFC compression is refused by design.
	coreSeedsAccepted(t, seeds[:6], FormatAIFF)
}
