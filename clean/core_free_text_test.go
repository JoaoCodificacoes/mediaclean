package clean

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
)

// The structures a player reads stay, without the free text they have room for.
func TestStructuresKeptWithoutTheirFreeText(t *testing.T) {
	gif := func(app string) []byte {
		b := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xFF\xFF\xFF")
		b = append(b, app...)
		return append(b, "\x2C\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02\x44\x01\x00\x3B"...)
	}
	loop := "\x21\xFF\x0BNETSCAPE2.0\x03\x01\x05\x00"
	res := mustClean(t, gif(loop+"\x0A"+canary+"\x00"), Options{})
	if bytes.Contains(res.Data, []byte(canary)) || !bytes.Contains(res.Data, []byte(loop+"\x00")) {
		t.Errorf("GIF loop: %q", res.Data)
	}

	aiff := func(form string, comm []byte) []byte {
		body := append([]byte(form), appendAIFFChunk(nil, "COMM", comm)...)
		body = appendAIFFChunk(body, "SSND", make([]byte, 12))
		return append(appendBE32([]byte("FORM"), uint32(len(body))), body...)
	}
	fields := append([]byte{0, 1, 0, 0, 0, 2, 0, 16}, 0x40, 0x0E, 0xAC, 0x44, 0, 0, 0, 0, 0, 0)
	named := append(append(append([]byte{}, fields...), "sowt\x0B"...), canary+"!"...)
	res = mustClean(t, aiff("AIFC", named), Options{})
	if bytes.Contains(res.Data, []byte(canary)) || !bytes.Contains(res.Data, []byte("sowt\x00\x00")) {
		t.Errorf("AIFC compression name: %q", res.Data)
	}
	res = mustClean(t, aiff("AIFF", append(append([]byte{}, fields...), canary...)), Options{})
	if bytes.Contains(res.Data, []byte(canary)) || !bytes.Contains(res.Data, fields) {
		t.Errorf("AIFF COMM tail: %q", res.Data)
	}
}

func TestMP4RoleAndApertureKeptOnlyWhenKnown(t *testing.T) {
	base := mfFile(mfSEI("x"), true)
	res := mustClean(t, base, Options{})
	for _, want := range []string{"role:2011\x00main\x00", "clef", "prof", "enof"} {
		if !bytes.Contains(res.Data, []byte(want)) {
			t.Errorf("%q is lost", want)
		}
	}
	// Same length, so the offsets in the file stay right.
	for _, r := range [][2]string{{"main\x00", "Jo S\x00"}, {"clef\x00", "Jo S\x00"}} {
		in := []byte(strings.ReplaceAll(string(base), r[0], r[1]))
		if bytes.Equal(in, base) {
			t.Fatalf("%q not planted", r[1])
		}
		if res := mustClean(t, in, Options{}); bytes.Contains(res.Data, []byte("Jo S")) {
			t.Errorf("%q kept in place of %q", r[1], r[0])
		}
	}
	res = mustClean(t, mfFileWithAperture(mfFull("clef", 0, 0, mfU32(1<<16, 0), []byte(canary))), Options{})
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Error("text after the aperture size kept")
	}
}

// The last frame is often cut short. Its header then claims bytes of the tag behind
// it, which must still be removed as a tag.
func TestMP3TagAfterACutFrameRemoved(t *testing.T) {
	tag := append([]byte("TAG"+canary), make([]byte, 125-len(canary))...)
	last := mp3Frame(2)
	in := append(append(mp3Frame(0), mp3Frame(1)...), last[:len(last)-90]...)
	res := mustClean(t, append(in, tag...), Options{})
	if bytes.Contains(res.Data, []byte(canary)) || countKind(res.Report.Removed, KindTags) != 1 {
		t.Errorf("ID3v1 tag kept: %+v", res.Report)
	}
}

func TestPNGChunksHoldNoMoreThanTheStandard(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	base := b.Bytes()
	end := len(base) - 12
	for name, chunk := range map[string][]byte{
		"IEND": nil,
		"gAMA": appendPNGChunk(nil, "gAMA", []byte("CANARY7731")),
		"pHYs": appendPNGChunk(nil, "pHYs", []byte("CANARY7731")),
		"bKGD": appendPNGChunk(nil, "bKGD", append(make([]byte, 800), "CANARY7731"...)),
	} {
		in := append(append([]byte{}, base[:end]...), chunk...)
		var iend []byte
		if name == "IEND" {
			iend = []byte("CANARY7731")
		}
		in = appendPNGChunk(in, "IEND", iend)
		res := mustClean(t, in, Options{})
		if bytes.Contains(res.Data, []byte("CANARY7731")) || len(res.Report.Removed) != 1 {
			t.Errorf("%s: %+v", name, res.Report)
		}
	}
}
