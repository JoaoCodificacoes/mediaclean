package clean

import "testing"

// adFrame is one raw ADTS AAC frame: a 7-byte header (no CRC, AAC LC, 44.1 kHz,
// stereo) and a fill element that holds an encoder name, as encoders write it.
func adFrame(text string) []byte {
	payload := append([]byte{0x60, byte(len(text))}, text...)
	n := 7 + len(payload)
	h := []byte{0xFF, 0xF1, 0x50, 0x80 | byte(n>>11), byte(n >> 3), byte(n<<5) | 0x1F, 0xFC}
	return append(h, payload...)
}

// adSeeds: ADTS frames with the encoder name in a fill element, and two frames
// in a row. Every seed is refused by design (see cleanADTS); the target checks
// that each input gets a typed refusal and never a panic.
func adSeeds() [][]byte {
	return [][]byte{
		adFrame("Lavc60.31.102 CANARY-ADTS"),
		append(adFrame("CANARY-ADTS-1"), adFrame("CANARY-ADTS-2")...),
		{0xFF, 0xF1},
	}
}

func FuzzADTS(f *testing.F) {
	for _, s := range adSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatAAC)
	})
}

func TestFuzzADTSSeedsRefused(t *testing.T) {
	for i, s := range adSeeds() {
		if _, err := Clean(t.Context(), s, Options{}); err == nil {
			t.Errorf("seed %d accepted; raw ADTS is refused by design", i)
		}
	}
}
