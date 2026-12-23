package clean

import (
	"encoding/binary"
	"testing"
)

// wvFmt is a PCM fmt chunk (16 bits, stereo, 44.1 kHz).
func wvFmt() []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint16(b[0:], 1)
	binary.LittleEndian.PutUint16(b[2:], 2)
	binary.LittleEndian.PutUint32(b[4:], 44100)
	binary.LittleEndian.PutUint32(b[8:], 44100*4)
	binary.LittleEndian.PutUint16(b[12:], 4)
	binary.LittleEndian.PutUint16(b[14:], 16)
	return riffPart("fmt ", b)
}

// wvExtensible is a WAVE_FORMAT_EXTENSIBLE fmt chunk with a channel mask. The
// mask is the speaker layout, which players use to place channels, so it is a
// playback value. The sub-format GUID is PCM.
func wvExtensible(mask uint32, channels uint16) []byte {
	b := make([]byte, 40)
	binary.LittleEndian.PutUint16(b[0:], 0xFFFE)
	binary.LittleEndian.PutUint16(b[2:], channels)
	binary.LittleEndian.PutUint32(b[4:], 48000)
	binary.LittleEndian.PutUint32(b[8:], 48000*2*uint32(channels))
	binary.LittleEndian.PutUint16(b[12:], 2*channels)
	binary.LittleEndian.PutUint16(b[14:], 16)
	binary.LittleEndian.PutUint16(b[16:], 22)
	binary.LittleEndian.PutUint16(b[18:], 16)
	binary.LittleEndian.PutUint32(b[20:], mask)
	copy(b[24:], []byte{1, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xAA, 0, 0x38, 0x9B, 0x71})
	return riffPart("fmt ", b)
}

// wvList makes a LIST chunk of the given type with its sub-chunks.
func wvList(kind string, subs ...[]byte) []byte {
	body := []byte(kind)
	for _, s := range subs {
		body = append(body, s...)
	}
	return riffPart("LIST", body)
}

// wvSeeds covers cleanWAV: PCM and extensible fmt with a 5.1 channel mask, fact,
// cue, smpl and inst (kept), LIST INFO and adtl with planted text, bext, iXML,
// an ID3 chunk, junk and PAD padding, chna (channel allocation), an unknown
// chunk, bytes after the data chunk, and RF64's ds64 (refused).
func wvSeeds() [][]byte {
	data := riffPart("data", []byte{1, 0, 2, 0, 3, 0, 4, 0})
	cue := riffPart("cue ", append(binary32(1), make([]byte, 24)...))
	smpl := riffPart("smpl", make([]byte, 36+24))
	inst := riffPart("inst", []byte{60, 0, 0, 0, 0, 0, 127, 0})
	fact := riffPart("fact", binary32(4))
	info := wvList("INFO", riffPart("IART", []byte("CANARY-WAV-ARTIST\x00")), riffPart("ISFT", []byte("CANARY-WAV-SOFT\x00")), riffPart("ICMT", []byte("CANARY-WAV-COMMENT\x00")))
	adtl := wvList("adtl", riffPart("labl", append(binary32(1), []byte("CANARY-WAV-LABEL\x00")...)))
	bext := riffPart("bext", append([]byte("CANARY-WAV-ORIGINATOR"), make([]byte, 602-21)...))
	ixml := riffPart("iXML", []byte("<BWFXML>CANARY-WAV-IXML</BWFXML>"))
	id3 := riffPart("id3 ", []byte("ID3\x03\x00\x00\x00\x00\x00\x00CANARY-WAV-ID3"))
	junk := riffPart("junk", make([]byte, 28))
	pad := riffPart("PAD ", []byte{0})
	chna := riffPart("chna", []byte{2, 0, 1, 0, 1, 0, 0, 0})
	unknown := riffPart("XYZW", []byte("CANARY-WAV-UNKNOWN"))
	ds64 := riffPart("ds64", make([]byte, 28))
	return [][]byte{
		riffContainer("WAVE", wvFmt(), data),
		riffContainer("WAVE", wvExtensible(0x3F, 6), data),
		riffContainer("WAVE", wvFmt(), fact, cue, smpl, inst, data),
		riffContainer("WAVE", wvFmt(), info, adtl, data),
		riffContainer("WAVE", wvFmt(), bext, ixml, id3, junk, pad, data),
		riffContainer("WAVE", wvFmt(), chna, unknown, data),
		riffContainer("WAVE", ds64, wvFmt(), data),
		append(riffContainer("WAVE", wvFmt(), data), []byte("CANARY-WAV-TAIL")...),
	}
}

// binary32 is a little-endian uint32 as bytes.
func binary32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

func FuzzWAV(f *testing.F) {
	for _, s := range wvSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatWAV)
		checkCanary(t, data, "CANARY-WAV")
	})
}

func TestFuzzWAVSeedsAccepted(t *testing.T) {
	seeds := wvSeeds()
	// ds64 (RF64) is refused by design; the others must be accepted.
	coreSeedsAccepted(t, append(seeds[:6:6], seeds[7]), FormatWAV)
}
