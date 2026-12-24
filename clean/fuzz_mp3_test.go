package clean

import "testing"

// m3Syncsafe encodes a size as four 7-bit bytes, the ID3v2 form.
func m3Syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}
}

// m3Frame makes an ID3v2.4 frame (4-byte id, syncsafe size, flags, body).
func m3Frame(id string, body []byte) []byte {
	out := []byte(id)
	out = append(out, m3Syncsafe(len(body))...)
	out = append(out, 0, 0)
	return append(out, body...)
}

// m3ID3v2 wraps frames in an ID3v2.4 tag.
func m3ID3v2(frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	out := []byte("ID3\x04\x00\x00")
	out = append(out, m3Syncsafe(len(body))...)
	return append(out, body...)
}

// m3XingFrame is the first frame with a Xing header and a LAME tag. The LAME
// tag holds the encoder delay and padding, which players need for gapless
// playback, so the seed plants values there.
func m3XingFrame() []byte {
	f := mp3Frame(0)
	copy(f[4+32:], []byte("Xing\x00\x00\x00\x03"))
	copy(f[4+32+8:], []byte("LAME3.100CANARY-MP3-LAME"))
	return f
}

// m3Seeds covers cleanMP3: an ID3v2 tag with text, comment, picture, user text
// and private frames; a Xing and LAME first frame; plain frames; bytes between
// frames; an ID3v1 tail; an APEv2 tail; and trailing bytes.
func m3Seeds() [][]byte {
	id3 := m3ID3v2(
		m3Frame("TIT2", append([]byte{3}, []byte("CANARY-MP3-TITLE")...)),
		m3Frame("COMM", append([]byte{3, 'e', 'n', 'g', 0}, []byte("CANARY-MP3-COMM")...)),
		m3Frame("APIC", append([]byte{0, 'i', 'm', 'a', 'g', 'e', '/', 'j', 'p', 'g', 0, 3, 0}, []byte("CANARY-MP3-PIC")...)),
		m3Frame("TXXX", append([]byte{3}, []byte("CANARY-MP3-TXXX\x00value")...)),
		m3Frame("PRIV", []byte("CANARY-MP3-PRIV\x00data")),
	)
	id1 := append([]byte("TAG"), append([]byte("CANARY-MP3-ID1"), make([]byte, 128-3-14)...)...)
	ape := append([]byte("APETAGEX\xd0\x07\x00\x00"), 32, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	ape = append(ape, []byte("CANARY-MP3-APE")...)
	return [][]byte{
		append(mp3Frame(0), mp3Frame(1)...),
		append(append(id3, m3XingFrame()...), mp3Frame(2)...),
		append(append(mp3Frame(0), []byte("junk between frames")...), mp3Frame(1)...),
		append(mp3Frame(0), id1...),
		append(mp3Frame(0), ape...),
		append(mp3Frame(0), []byte("CANARY-MP3-TAIL")...),
		append(append(id3, mp3Frame(0)...), id1...),
	}
}

func FuzzMP3(f *testing.F) {
	for _, s := range m3Seeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatMP3)
		checkCanary(t, data, "CANARY-MP3")
	})
}

func TestFuzzMP3SeedsAccepted(t *testing.T) {
	coreSeedsAccepted(t, m3Seeds(), FormatMP3)
}
