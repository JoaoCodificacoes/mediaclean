package clean

import (
	"bytes"
	"encoding/binary"
)

// arwCanaryLong is an unknown numeric entry (tag 0x7731) with a recognisable value.
// It must not survive cleaning in the raw IFD or in the SR2 sub-IFD.
const arwCanaryLong = 0x77317731

// arwKey is the SR2 key the Sony bodies store in tag 0x7221 (the same in every
// tested body).
const arwKey = 1144201745

// arwLayout gives the offsets the tests read or patch in a generated ARW.
type arwLayout struct {
	ifd0, raw, sr2Table, sr2Window int
}

// arwGenerate builds a Sony ARW with a canary in each field the cleaner removes:
// the IFD0 software string, the Exif date, the maker note, the GPS block, a gap
// that no structure claims, the tail, a raw-IFD string and an SR2 string that is
// encrypted with the Sony keystream. The decoding entries have known values.
func arwGenerate(model string) ([]byte, arwLayout) {
	w := &cr2Buf{b: []byte("II*\x00\x00\x00\x00\x00")}
	makeOff := w.add([]byte("SONY\x00"))
	modelOff := w.add([]byte(model + "\x00"))
	swOff := w.add([]byte(canary + "-software\x00"))
	strip := w.add(bytes.Repeat([]byte{0x55}, 64))
	dateOff := w.add([]byte(canary + "-date\x00"))
	mText := w.add([]byte(canary + "-maker\x00"))
	mkOff, _ := w.table([][]byte{
		cr2Ent(0x0010, 2, uint32(len(canary)+8), uint32(mText)),
		cr2Ent(0xb001, 3, 1, 388),
	}, 0)
	w.add([]byte(canary + "-gap\x00"))
	gpsStr := w.add([]byte(canary + "-gps\x00"))
	gpsOff, _ := w.table([][]byte{cr2Ent(0x0001, 2, uint32(len(canary)+5), uint32(gpsStr))}, 0)
	exifOff, _ := w.table([][]byte{
		cr2Ent(0x9003, 2, uint32(len(canary)+7), uint32(dateOff)),
		cr2Ent(0x927c, 7, 64, uint32(mkOff)),
	}, 0)
	blackOff := w.add(shorts(512, 512, 512, 512))
	wbOff := w.add(shorts(1024, 1024, 1024, 1024))
	rawStr := w.add([]byte(canary + "-raw\x00"))
	rawOff, _ := w.table([][]byte{
		cr2Ent(0x0100, 3, 1, 4),
		cr2Ent(0x0101, 3, 1, 4),
		cr2Ent(0x0102, 3, 1, 16),
		cr2Ent(0x0103, 3, 1, 1),
		cr2Ent(0x0106, 3, 1, 32803),
		cr2Ent(0x0111, 4, 1, uint32(strip)),
		cr2Ent(0x0115, 3, 1, 1),
		cr2Ent(0x0116, 3, 1, 4),
		cr2Ent(0x0117, 4, 1, 64),
		cr2Ent(0x7010, 3, 1, 1),
		cr2Ent(0x7011, 3, 1, 1),
		cr2Ent(0x7310, 3, 4, uint32(blackOff)),
		cr2Ent(0x7313, 8, 4, uint32(wbOff)),
		cr2Ent(0x7731, 4, 1, arwCanaryLong),
		cr2Ent(0x7f00, 2, uint32(len(canary)+5), uint32(rawStr)),
		cr2Ent(0xc61d, 4, 1, 0),
	}, 0)
	// SR2 window: a sub-IFD of three entries, then its values, encrypted in place.
	base := len(w.b)
	const tableLen = 2 + 4*12 + 4
	v310 := base + tableLen
	v313 := v310 + 8
	vCan := v313 + 8
	win := binary.LittleEndian.AppendUint16(nil, 4)
	win = append(win, cr2Ent(0x7310, 3, 4, uint32(v310))...)
	win = append(win, cr2Ent(0x7313, 8, 4, uint32(v313))...)
	win = append(win, cr2Ent(0x7731, 4, 1, arwCanaryLong)...)
	win = append(win, cr2Ent(0x7900, 2, uint32(len(canary)+5), uint32(vCan))...)
	win = binary.LittleEndian.AppendUint32(win, 0)
	win = append(win, shorts(512, 512, 512, 512)...)
	win = append(win, shorts(1024, 1024, 1024, 1024)...)
	win = append(win, []byte(canary+"-sr2\x00")...)
	arwKeystream(win, arwKey)
	w.add(win)
	tableOff, _ := w.table([][]byte{
		cr2Ent(0x7200, 4, 1, uint32(base)),
		cr2Ent(0x7201, 4, 1, uint32(len(win))),
		cr2Ent(0x7221, 4, 1, arwKey),
	}, 0)
	ifd1Off, _ := w.table([][]byte{cr2Ent(0x0100, 3, 1, 160)}, 0)
	ifd0Off, _ := w.table([][]byte{
		cr2Ent(0x010f, 2, 5, uint32(makeOff)),
		cr2Ent(0x0110, 2, uint32(len(model)+1), uint32(modelOff)),
		cr2Ent(0x0112, 3, 1, 1),
		cr2Ent(0x0131, 2, uint32(len(canary)+10), uint32(swOff)),
		cr2Ent(0x014a, 4, 1, uint32(rawOff)),
		cr2Ent(0x8769, 4, 1, uint32(exifOff)),
		cr2Ent(0x8825, 4, 1, uint32(gpsOff)),
		cr2Ent(0xc634, 4, 1, uint32(tableOff)),
	}, uint32(ifd1Off))
	w.add([]byte(canary + "-tail\x00"))
	binary.LittleEndian.PutUint32(w.b[4:], uint32(ifd0Off))
	return w.b, arwLayout{ifd0: ifd0Off, raw: rawOff, sr2Table: tableOff, sr2Window: base}
}

// arwEntry returns the absolute position of the entry with tag in the IFD at off,
// or -1.
func arwEntry(data []byte, off int, tag uint16) int {
	n := int(binary.LittleEndian.Uint16(data[off:]))
	for i := 0; i < n; i++ {
		p := off + 2 + 12*i
		if binary.LittleEndian.Uint16(data[p:]) == tag {
			return p
		}
	}
	return -1
}

// arwGenerateTiled builds a Sony ARW whose raw IFD is tiled with compression 7
// (lossless JPEG in Sony's newer bodies), with the tile offset and count arrays
// out of line. The tile bytes are a pattern that must survive unchanged; a canary
// in a gap must not.
func arwGenerateTiled(model string) ([]byte, arwLayout) {
	w := &cr2Buf{b: []byte("II*\x00\x00\x00\x00\x00")}
	makeOff := w.add([]byte("SONY\x00"))
	modelOff := w.add([]byte(model + "\x00"))
	w.add([]byte(canary + "-gap\x00"))
	tile0 := w.add(bytes.Repeat([]byte{0xa7}, 96))
	tile1 := w.add(bytes.Repeat([]byte{0x3c}, 96))
	offArr := w.add(append(binary.LittleEndian.AppendUint32(nil, uint32(tile0)), binary.LittleEndian.AppendUint32(nil, uint32(tile1))...))
	cntArr := w.add(append(binary.LittleEndian.AppendUint32(nil, 96), binary.LittleEndian.AppendUint32(nil, 96)...))
	blackOff := w.add(shorts(512, 512, 512, 512))
	wbOff := w.add(shorts(1024, 1024, 1024, 1024))
	rawOff, _ := w.table([][]byte{
		cr2Ent(0x0100, 3, 1, 4),
		cr2Ent(0x0101, 3, 1, 4),
		cr2Ent(0x0102, 3, 1, 14),
		cr2Ent(0x0103, 3, 1, 7),
		cr2Ent(0x0106, 3, 1, 32803),
		cr2Ent(0x0142, 3, 1, 512),
		cr2Ent(0x0143, 3, 1, 512),
		cr2Ent(0x0144, 4, 2, uint32(offArr)),
		cr2Ent(0x0145, 4, 2, uint32(cntArr)),
		cr2Ent(0x7310, 3, 4, uint32(blackOff)),
		cr2Ent(0x7313, 3, 4, uint32(wbOff)),
	}, 0)
	// An empty SR2 sub-IFD (count 0, no next pointer), encrypted like the real ones.
	win := binary.LittleEndian.AppendUint16(nil, 0)
	win = binary.LittleEndian.AppendUint32(win, 0)
	arwKeystream(win, arwKey)
	winOff := w.add(win)
	tableOff, _ := w.table([][]byte{
		cr2Ent(0x7200, 4, 1, uint32(winOff)),
		cr2Ent(0x7201, 4, 1, uint32(len(win))),
		cr2Ent(0x7221, 4, 1, arwKey),
	}, 0)
	ifd0Off, _ := w.table([][]byte{
		cr2Ent(0x010f, 2, 5, uint32(makeOff)),
		cr2Ent(0x0110, 2, uint32(len(model)+1), uint32(modelOff)),
		cr2Ent(0x014a, 4, 1, uint32(rawOff)),
		cr2Ent(0xc634, 4, 1, uint32(tableOff)),
	}, 0)
	binary.LittleEndian.PutUint32(w.b[4:], uint32(ifd0Off))
	return w.b, arwLayout{ifd0: ifd0Off, raw: rawOff, sr2Table: tableOff}
}
