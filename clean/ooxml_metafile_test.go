package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// emfFixture builds an EMF with a description, a comment record holding a
// canary, a text record with visible text, and an end-of-file record.
func emfFixture(desc string, comment []byte, text string) []byte {
	descUTF16 := []byte{}
	for _, c := range desc {
		descUTF16 = append(descUTF16, byte(c), 0)
	}
	hsize := 88 + len(descUTF16)
	h := make([]byte, hsize)
	binary.LittleEndian.PutUint32(h[0:], 1)
	binary.LittleEndian.PutUint32(h[4:], uint32(hsize))
	binary.LittleEndian.PutUint32(h[40:], 0x464D4520)
	binary.LittleEndian.PutUint32(h[44:], 0x10000)
	binary.LittleEndian.PutUint32(h[60:], uint32(len(desc)))
	binary.LittleEndian.PutUint32(h[64:], 88)
	copy(h[88:], descUTF16)
	var recs bytes.Buffer
	rec := func(typ uint32, body []byte) {
		for (8+len(body))%4 != 0 {
			body = append(body, 0)
		}
		b := make([]byte, 8+len(body))
		binary.LittleEndian.PutUint32(b[0:], typ)
		binary.LittleEndian.PutUint32(b[4:], uint32(len(b)))
		copy(b[8:], body)
		recs.Write(b)
	}
	rec(emrComment, append([]byte{byte(len(comment)), 0, 0, 0}, comment...))
	rec(84, []byte(text)) // EMR_EXTTEXTOUTW, body holds the visible text
	rec(emrEOF, []byte{0, 0, 0, 0, 16, 0, 0, 0, 20, 0, 0, 0})
	out := append(h, recs.Bytes()...)
	binary.LittleEndian.PutUint32(out[48:], uint32(len(out)))
	binary.LittleEndian.PutUint32(out[52:], 3)
	return out
}

// wmfFixture builds a placeable WMF with an escape record holding a canary, a
// text-out record with visible text, and the end record.
func wmfFixture(escape, text string) []byte {
	var out []byte
	ph := make([]byte, 22)
	binary.LittleEndian.PutUint32(ph[0:], wmfPlaceable)
	binary.LittleEndian.PutUint16(ph[10:], 1000)
	binary.LittleEndian.PutUint16(ph[12:], 1000)
	binary.LittleEndian.PutUint16(ph[14:], 1440)
	binary.LittleEndian.PutUint16(ph[16:], 1440)
	out = append(out, ph...)
	std := make([]byte, 18)
	binary.LittleEndian.PutUint16(std[0:], 1)
	binary.LittleEndian.PutUint16(std[2:], 9)
	binary.LittleEndian.PutUint16(std[4:], 0x300)
	out = append(out, std...)
	word := func(fn uint16, params []byte) {
		n := 3 + (len(params)+1)/2
		r := make([]byte, n*2)
		binary.LittleEndian.PutUint32(r[0:], uint32(n))
		binary.LittleEndian.PutUint16(r[4:], fn)
		copy(r[6:], params)
		out = append(out, r...)
	}
	if escape != "" {
		word(wmfEscape, []byte(escape))
	}
	word(0x0521, []byte(text))
	word(0, nil)
	return out
}

// pptFixtureWithMetafile puts a picture part in a DOCX that refers to it.
func docxWithPicture(t *testing.T, name, ct string, pic []byte) ([]byte, map[string]string) {
	t.Helper()
	p, ov := docxParts()
	p.put("word/_rels/document.xml.rels", docxDocRels(
		[4]string{"rId20", relBase + "image", "media/" + name, ""},
	))
	p.putBytes("word/media/"+name, pic)
	ov["word/media/"+name] = ct
	return p.finish(ov), ov
}

func TestMetafileEMFDescriptionRemoved(t *testing.T) {
	pic := emfFixture("CANARYEMFDESC7731", nil, "VISIBLEEMF7731")
	res := mustClean(t, mustDocx(t, pic, "image1.emf", "image/x-emf"), Options{})
	media := readPkg(t, res.Data)["word/media/image1.emf"]
	if bytes.Contains(media, []byte("CANARYEMF")) {
		t.Error("EMF description survived")
	}
	if !bytes.Contains(media, []byte("VISIBLEEMF7731")) {
		t.Error("EMF visible text was dropped")
	}
	if int(binary.LittleEndian.Uint32(media[48:])) != len(media) {
		t.Error("EMF header byte count does not match the file")
	}
}

func TestMetafileEMFCommentWithDataRefused(t *testing.T) {
	pic := emfFixture("d", []byte("GDICCANARYCOMMENT7731"), "VISIBLEEMF7731")
	_, err := Clean(context.Background(), mustDocx(t, pic, "image1.emf", "image/x-emf"), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestMetafileWMFEscapeRefused(t *testing.T) {
	pic := wmfFixture("CANARYWMFESC7731", "VISIBLEWMF7731")
	_, err := Clean(context.Background(), mustDocx(t, pic, "image2.wmf", "image/x-wmf"), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestMetafileWMFWithoutEscapeCleans(t *testing.T) {
	pic := wmfFixture("", "VISIBLEWMF7731")
	res := mustClean(t, mustDocx(t, pic, "image2.wmf", "image/x-wmf"), Options{})
	media := readPkg(t, res.Data)["word/media/image2.wmf"]
	if !bytes.Contains(media, []byte("VISIBLEWMF7731")) {
		t.Error("WMF visible text was dropped")
	}
}

func TestMetafileWithJPEGStreamRefused(t *testing.T) {
	jpegRec := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("CANARYJPEG7731")...)
	pic := emfFixture("d", nil, "x")
	// Replace the text record body with a bitmap record that holds a JPEG.
	for (8+len(jpegRec))%4 != 0 {
		jpegRec = append(jpegRec, 0)
	}
	bmp := make([]byte, 8+len(jpegRec))
	binary.LittleEndian.PutUint32(bmp[0:], 81)
	binary.LittleEndian.PutUint32(bmp[4:], uint32(len(bmp)))
	copy(bmp[8:], jpegRec)
	pic = append(pic[:len(pic)-20-8-4], append(bmp, pic[len(pic)-20:]...)...)
	_, err := Clean(context.Background(), mustDocx(t, pic, "image3.emf", "image/x-emf"), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func mustDocx(t *testing.T, pic []byte, name, ct string) []byte {
	t.Helper()
	data, _ := docxWithPicture(t, name, ct, pic)
	return data
}

// A GDI BeginGroup comment keeps the group and clears its description.
func TestMetafileEMFBeginGroupDescriptionCleared(t *testing.T) {
	// Identifier GDIC, comment type BeginGroup, a rectangle, then the name.
	body := make([]byte, 0, 64)
	body = append(body, []byte("GDIC")...)
	body = append(body, 2, 0, 0, 0)
	body = append(body, make([]byte, 16)...)
	body = append(body, []byte("G\x00R\x00O\x00U\x00P\x00C\x00A\x00N\x00A\x00R\x00Y\x00")...)
	pic := emfFixture("d", body, "VISIBLEEMF7731")
	res := mustClean(t, mustDocx(t, pic, "image1.emf", "image/x-emf"), Options{})
	media := readPkg(t, res.Data)["word/media/image1.emf"]
	if bytes.Contains(media, []byte("C\x00A\x00N\x00A")) {
		t.Error("group description survived")
	}
	if !bytes.Contains(media, []byte("GDIC")) {
		t.Error("group comment was dropped")
	}
}
