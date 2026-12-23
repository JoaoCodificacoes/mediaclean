package clean

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// arwSR2Tags decrypts the SR2 window at off with length n and returns its tags.
func arwSR2Tags(t *testing.T, data []byte, off, n int) []uint16 {
	t.Helper()
	win := append([]byte(nil), data[off:off+n]...)
	arwKeystream(win, arwKey)
	cnt := int(binary.LittleEndian.Uint16(win))
	var tags []uint16
	for i := 0; i < cnt; i++ {
		tags = append(tags, binary.LittleEndian.Uint16(win[2+12*i:]))
	}
	return tags
}

// arwSR2Window reads the SR2 sub-IFD window offset and length from the cleaned file.
func arwSR2Window(t *testing.T, data []byte, lay arwLayout) (int, int) {
	t.Helper()
	off := cr2Find(data, lay.sr2Table, 0x7200)
	n := cr2Find(data, lay.sr2Table, 0x7201)
	if off < 0 || n < 0 {
		t.Fatal("SR2 table lost its offset or length")
	}
	return off, n
}

func TestARWGeneratedFileHasCanaries(t *testing.T) {
	data, _ := arwGenerate("DSC-HX95")
	if !bytes.Contains(data, []byte(canary+"-software")) {
		t.Fatal("generated file has no plain canary; the test would prove nothing")
	}
}

func TestARWCanariesRemoved(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatalf("a plain canary survived cleaning")
	}
	off, n := arwSR2Window(t, res.Data, lay)
	win := append([]byte(nil), res.Data[off:off+n]...)
	arwKeystream(win, arwKey)
	if bytes.Contains(win, []byte(canary)) {
		t.Fatal("the SR2 string canary survived cleaning")
	}
}

func TestARWKeepsDecodingEntries(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	ifd0 := lay.ifd0
	for _, tag := range []uint16{0x010f, 0x0110, 0x0112, 0x014a, 0x8769, 0xc634} {
		if cr2Find(res.Data, ifd0, tag) < 0 {
			t.Errorf("IFD0 lost tag %#x", tag)
		}
	}
	for _, tag := range []uint16{0x0131, 0x8825} {
		if arwEntry(res.Data, ifd0, tag) >= 0 {
			t.Errorf("IFD0 kept private tag %#x", tag)
		}
	}
	raw := int(binary.LittleEndian.Uint32(res.Data[arwEntry(res.Data, ifd0, 0x014a)+8:]))
	for _, tag := range []uint16{0x0100, 0x0111, 0x0117, 0x7010, 0x7310, 0x7313, 0xc61d} {
		if arwEntry(res.Data, raw, tag) < 0 {
			t.Errorf("raw IFD lost tag %#x", tag)
		}
	}
	if arwEntry(res.Data, raw, 0x7f00) >= 0 {
		t.Error("raw IFD kept the private string tag 0x7f00")
	}
	p := arwEntry(res.Data, raw, 0x7313)
	vo := int(binary.LittleEndian.Uint32(res.Data[p+8:]))
	if got := binary.LittleEndian.Uint16(res.Data[vo:]); got != 1024 {
		t.Errorf("white balance value = %d, want 1024", got)
	}
}

func TestARWSR2KeepsOnlyWhiteBalance(t *testing.T) {
	data, lay := arwGenerate("DSC-HX95")
	res := cr2Clean(t, data)
	off, n := arwSR2Window(t, res.Data, lay)
	tags := arwSR2Tags(t, res.Data, off, n)
	if len(tags) != 1 || tags[0] != 0x7313 {
		t.Fatalf("SR2 tags after cleaning = %#v, want only 0x7313", tags)
	}
}

func TestARWRefusesUnlistedBody(t *testing.T) {
	data, _ := arwGenerate("DSLR-A100")
	_, err := Clean(t.Context(), data, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestARWIdempotent(t *testing.T) {
	data, _ := arwGenerate("DSC-HX95")
	first := cr2Clean(t, data).Data
	second := cr2Clean(t, first).Data
	if !bytes.Equal(first, second) {
		t.Fatal("a second pass changed the cleaned file")
	}
}

func TestARWHostileOffsetsAreRefused(t *testing.T) {
	cases := []struct {
		name  string
		patch func(data []byte, lay arwLayout)
	}{
		{"sr2 window past the file", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint32(d[arwEntry(d, l.sr2Table, 0x7201)+8:], 0x7fffffff)
		}},
		{"sr2 key missing", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint16(d[arwEntry(d, l.sr2Table, 0x7221):], 0xfffe)
		}},
		{"raw pointer missing", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint16(d[arwEntry(d, l.ifd0, 0x014a):], 0xfffe)
		}},
		{"raw IFD count huge", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint16(d[l.raw:], 0xffff)
		}},
		{"ifd0 offset past the file", func(d []byte, l arwLayout) {
			binary.LittleEndian.PutUint32(d[4:], 0x7ffffff0)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, lay := arwGenerate("DSC-HX95")
			c.patch(data, lay)
			if _, err := Clean(t.Context(), data, Options{}); err == nil {
				t.Fatal("hostile file was accepted")
			}
		})
	}
}

// TestARWMutationsDoNotPanic flips bytes in the generated file, one at a time
// across the whole file, and checks the cleaner returns instead of panicking.
func TestARWMutationsDoNotPanic(t *testing.T) {
	data, _ := arwGenerate("DSC-HX95")
	for i := 0; i < len(data); i += 7 {
		m := append([]byte(nil), data...)
		m[i] ^= 0xff
		_, _ = Clean(t.Context(), m, Options{})
	}
}
