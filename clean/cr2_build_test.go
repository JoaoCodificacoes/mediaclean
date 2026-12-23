package clean

import (
	"context"
	"encoding/binary"
	"testing"
)

// cr2Buf builds a CR2 file in memory. Values are appended before the table that
// points to them, so every offset is known when the table is written.
type cr2Buf struct{ b []byte }

func (w *cr2Buf) add(p []byte) int {
	off := len(w.b)
	w.b = append(w.b, p...)
	return off
}

// cr2Ent builds one 12-byte IFD entry. A value of four bytes or fewer is inline.
func cr2Ent(tag, typ uint16, cnt uint32, val uint32) []byte {
	e := make([]byte, 12)
	binary.LittleEndian.PutUint16(e[0:], tag)
	binary.LittleEndian.PutUint16(e[2:], typ)
	binary.LittleEndian.PutUint32(e[4:], cnt)
	binary.LittleEndian.PutUint32(e[8:], val)
	return e
}

// table appends an IFD table with the entries and a next pointer. It returns the
// table offset and the position of the next pointer.
func (w *cr2Buf) table(ents [][]byte, next uint32) (int, int) {
	off := len(w.b)
	w.b = binary.LittleEndian.AppendUint16(w.b, uint16(len(ents)))
	for _, e := range ents {
		w.b = append(w.b, e...)
	}
	nextPos := len(w.b)
	w.b = binary.LittleEndian.AppendUint32(w.b, next)
	return off, nextPos
}

// cr2Layout gives the positions the hostile tests patch.
type cr2Layout struct {
	ifd0, ifd0Next, exif, maker, raw, rawStrip int
	cameraSettings                             int
	ifd0PreviewStrip                           int // position of IFD0's 0x0111 entry
}

// cr2Canary is text that must not survive cleaning, in every private field.
const cr2Canary = canary

// cr2Generate builds a Canon CR2 with a canary in each field the cleaner removes,
// canaries in the gaps and tail that no structure claims, a JPEG thumbnail with an
// Exif canary, and the decoding maker-note entries with known values.
func cr2Generate() ([]byte, cr2Layout) {
	w := &cr2Buf{b: make([]byte, 16)}
	copy(w.b, "II*\x00")
	copy(w.b[8:], "CR\x02\x00")
	w.add([]byte("GAP " + cr2Canary + " unreferenced bytes\x00"))

	makeOff := w.add([]byte("Canon\x00"))
	model := w.add([]byte("Canon EOS 40D\x00"))
	date := w.add([]byte("2017:12:18 " + cr2Canary + "\x00"))
	software := w.add([]byte(cr2Canary + " software\x00"))
	exifDate := w.add([]byte(cr2Canary + " 2017:12:18 20:05:21\x00"))
	gpsDate := w.add([]byte(cr2Canary + " gps\x00"))
	owner := w.add([]byte(cr2Canary + " owner\x00"))
	firmware := w.add([]byte(cr2Canary + " firmware\x00"))
	camInfo := w.add(append([]byte(cr2Canary+" camera info"), make2(40)...))
	cameraSettings := w.add(shorts(6, 1, 2, 3, 4, 5, 6))
	shotInfo := w.add(shorts(5, 100, 100, 7, 8))
	sensorInfo := w.add(shorts(5, 0, 0, 3000, 2000))
	colorData := w.add(shorts(20, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20))
	exifVersion := w.add([]byte("0230"))

	// Maker note: an IFD of Canon entries at an absolute offset.
	mnEnts := [][]byte{
		cr2Ent(0x0001, 3, 6, uint32(cameraSettings)),
		cr2Ent(0x0004, 3, 5, uint32(shotInfo)),
		cr2Ent(0x0007, 2, uint32(len(cr2Canary)+10), uint32(firmware)),
		cr2Ent(0x0009, 2, uint32(len(cr2Canary)+7), uint32(owner)),
		cr2Ent(0x000d, 7, uint32(40+len(cr2Canary)+12), uint32(camInfo)),
		cr2Ent(0x000c, 4, 1, 0x00c0ffee), // serial number, inline
		cr2Ent(0x0010, 4, 1, 0x0000008a), // CanonModelID, kept
		cr2Ent(0x00e0, 3, 5, uint32(sensorInfo)),
		cr2Ent(0x4001, 3, 20, uint32(colorData)),
	}
	maker, _ := w.table(mnEnts, 0)

	// Exif IFD: a date, the version, and the maker note.
	exifEnts := [][]byte{
		cr2Ent(0x9000, 7, 4, uint32(exifVersion)),
		cr2Ent(0x9003, 2, uint32(len(cr2Canary)+21), uint32(exifDate)),
		cr2Ent(0x927c, 7, 16, uint32(maker)),
	}
	exif, _ := w.table(exifEnts, 0)

	// GPS IFD with a canary value; the cleaner drops it, so the value is unclaimed.
	gps, _ := w.table([][]byte{cr2Ent(0x0007, 2, uint32(len(cr2Canary)+5), uint32(gpsDate))}, 0)
	_ = gps

	// The JPEG thumbnail (IFD1) carries an Exif APP1 segment with a canary.
	jpeg := cr2FakeJPEG()
	jpegOff := w.add(jpeg)

	rawPix := w.add(make2(128))
	previewPix := w.add(make2(192))
	colorSlices := w.add(shorts(4, 1, 2, 3, 4))

	// IFD2 is the raw IFD; IFD1 links to it.
	raw, _ := w.table([][]byte{
		cr2Ent(0x0100, 3, 1, 8),
		cr2Ent(0x0101, 3, 1, 8),
		cr2Ent(0x0102, 3, 1, 16),
		cr2Ent(0x0103, 3, 1, 1),
		cr2Ent(0x0106, 3, 1, 32803),
		cr2Ent(0x0111, 4, 1, uint32(rawPix)),
		cr2Ent(0x0115, 3, 1, 1),
		cr2Ent(0x0116, 3, 1, 8),
		cr2Ent(0x0117, 4, 1, 128),
		cr2Ent(0xc5d8, 4, 1, 1),
		cr2Ent(0xc5e0, 4, 1, 1),
		cr2Ent(0xc640, 3, 4, uint32(colorSlices)),
	}, 0)

	// IFD1: the thumbnail JPEG.
	thumb, thumbNext := w.table([][]byte{
		cr2Ent(0x0201, 4, 1, uint32(jpegOff)),
		cr2Ent(0x0202, 4, 1, uint32(len(jpeg))),
	}, uint32(raw))

	// IFD0: the preview strip, the identifiers, and the pointers.
	ifd0Ents := [][]byte{
		cr2Ent(0x0100, 3, 1, 8),
		cr2Ent(0x0101, 3, 1, 8),
		cr2Ent(0x0102, 3, 1, 8),
		cr2Ent(0x0103, 3, 1, 1),
		cr2Ent(0x010f, 2, 6, uint32(makeOff)),
		cr2Ent(0x0110, 2, 14, uint32(model)),
		cr2Ent(0x0111, 4, 1, uint32(previewPix)),
		cr2Ent(0x0117, 4, 1, 192),
		cr2Ent(0x0131, 2, uint32(len(cr2Canary)+10), uint32(software)),
		cr2Ent(0x0132, 2, 22, uint32(date)),
		cr2Ent(0x8769, 4, 1, uint32(exif)),
		cr2Ent(0x8825, 4, 1, uint32(gps)),
	}
	ifd0, ifd0Next := w.table(ifd0Ents, uint32(thumb))
	_ = thumbNext

	binary.LittleEndian.PutUint32(w.b[4:], uint32(ifd0))
	w.add([]byte("TAIL " + cr2Canary + " after the last structure"))
	return w.b, cr2Layout{
		ifd0: ifd0, ifd0Next: ifd0Next, exif: exif, maker: maker, raw: raw, rawStrip: rawPix,
		cameraSettings:   cameraSettings,
		ifd0PreviewStrip: ifd0 + 2 + 12*6,
	}
}

// make2 returns n bytes of a repeating non-zero pattern.
func make2(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(1 + i%250)
	}
	return b
}

// shorts returns the values as little-endian SHORTs.
func shorts(vals ...int) []byte {
	var b []byte
	for _, v := range vals {
		b = binary.LittleEndian.AppendUint16(b, uint16(v))
	}
	return b
}

// cr2FakeJPEG returns a minimal baseline JPEG with an Exif APP1 segment that holds
// a canary. The scan is a stub: the cleaner removes APP1 and keeps the frame.
func cr2FakeJPEG() []byte {
	app1 := append([]byte("Exif\x00\x00"), []byte(cr2Canary+" preview exif")...)
	b := []byte{0xFF, 0xD8}
	b = append(b, 0xFF, 0xE1)
	b = binary.BigEndian.AppendUint16(b, uint16(2+len(app1)))
	b = append(b, app1...)
	sof := []byte{8, 0, 8, 0, 8, 1, 1, 0x11, 0}
	b = append(b, 0xFF, 0xC0)
	b = binary.BigEndian.AppendUint16(b, uint16(2+len(sof)))
	b = append(b, sof...)
	sos := []byte{1, 1, 0, 0, 63, 0}
	b = append(b, 0xFF, 0xDA)
	b = binary.BigEndian.AppendUint16(b, uint16(2+len(sos)))
	b = append(b, sos...)
	b = append(b, 0x00, 0x00, 0x00)
	b = append(b, 0xFF, 0xD9)
	return b
}

// cr2Clean runs the cleaner on a generated file and fails the test on an error.
func cr2Clean(t *testing.T, data []byte) Result {
	t.Helper()
	res, err := Clean(context.Background(), data, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	return res
}
