package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// psdUnicode writes a PSD unicode string: a count of UTF-16 units, then the units.
func psdUnicode(b []byte, s string) []byte {
	u := utf16.Encode([]rune(s))
	b = binary.BigEndian.AppendUint32(b, uint32(len(u)))
	for _, c := range u {
		b = binary.BigEndian.AppendUint16(b, c)
	}
	return b
}

// psdLinkRecord builds a linked-file record of kind "liFD" (embedded data) for
// the given version, with name as the original file name.
func psdLinkRecord(version uint32, name string, ftype string, data []byte) []byte {
	var b []byte
	b = append(b, "liFD"...)
	b = binary.BigEndian.AppendUint32(b, version)
	b = append(b, byte(len("u1")), 'u', '1') // unique ID, Pascal string
	b = psdUnicode(b, name)
	b = append(b, ftype...)
	b = append(b, "8BIM"...)
	b = binary.BigEndian.AppendUint64(b, uint64(len(data)))
	b = append(b, 0) // no open-file descriptor
	b = append(b, data...)
	if version >= 5 {
		b = psdUnicode(b, "") // child ID
	}
	if version >= 6 {
		b = binary.BigEndian.AppendUint64(b, 0) // modification time
	}
	if version >= 7 {
		b = append(b, 0) // lock state
	}
	if version >= 8 {
		b = psdEmptyDescriptorBlock(b)
	}
	return b
}

// TestPSDLinkedFileCleaned checks that an embedded file in a linked-file block
// is cleaned with its own cleaner, and that the block is kept with its unique ID.
func TestPSDLinkedFileCleaned(t *testing.T) {
	embedded := hiddenTIFF(false, false)
	for _, version := range []uint32{3, 8} {
		rec := psdLinkRecord(version, "secret "+canary, "TIFF", embedded)
		data := buildPSD(psdSpec{blocks: []psdBlock{{key: "lnk2", data: rec}}, merged: psdRawMerged()})
		res, err := Clean(context.Background(), data, Options{})
		if err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		if bytes.Contains(res.Data, []byte(canary)) {
			t.Fatalf("version %d: canary survives in the linked file or its name", version)
		}
		if !bytes.Contains(res.Data, []byte("liFD")) {
			t.Fatalf("version %d: linked-file block was removed", version)
		}
		if !bytes.Contains(res.Data, []byte("u1")) {
			t.Fatalf("version %d: unique ID was not kept", version)
		}
	}
}
