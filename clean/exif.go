package clean

import (
	"encoding/binary"
	"fmt"
)

// The Exif helpers read a TIFF block only to list what it holds. No value is
// copied out of it: a cleaned file gets a freshly built orientation tag at most
// (see exifOrientationOnly). Every offset and count is checked against the
// block, and the IFD walk stops after a fixed number of entries, so a hostile
// block cannot loop or read outside itself.

const (
	tagOrientation     = 0x0112
	tagExifIFD         = 0x8769
	tagGPSIFD          = 0x8825
	tagInteropIFD      = 0xA005
	maxExifEntries     = 4096
	exifEntrySize      = 12
	tiffHeaderSize     = 8
	tiffMagic          = 42
	exifOrientationLen = 12 // one IFD entry for orientation
)

// exifTagKind maps a TIFF tag to the kind of data it holds. Tags not listed are
// counted as user data. The list covers the tags that identify a person, a
// device, a place or a time, plus the Windows XP fields that are typed by users.
func exifTagKind(tag uint16) Kind {
	switch tag {
	case 0x010F, 0x0110, 0xA430, 0xA431, 0xA432, 0xA433, 0xA434, 0xA435, 0x927C:
		return KindDevice
	case 0x0131:
		return KindSoftware
	case 0x013B, 0x8298, 0x9C9D, 0x9C9E:
		return KindAuthor
	case 0x0132, 0x9003, 0x9004, 0x9290, 0x9291, 0x9292:
		return KindDates
	case 0x9286, 0x9C9C, 0x9C9B:
		return KindComment
	case 0x4746, 0x9C9F:
		return KindTags
	case tagOrientation:
		return KindOrientation
	}
	return KindUserData
}

// tiffReader is a bounded view of one TIFF block.
type tiffReader struct {
	b  []byte
	bo binary.ByteOrder
}

// newTIFF checks the TIFF header and returns a reader. ok is false when the
// block is too short or the byte-order mark is not II or MM.
func newTIFF(b []byte) (tiffReader, bool) {
	if len(b) < tiffHeaderSize {
		return tiffReader{}, false
	}
	var bo binary.ByteOrder
	switch string(b[0:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return tiffReader{}, false
	}
	if bo.Uint16(b[2:4]) != tiffMagic {
		return tiffReader{}, false
	}
	return tiffReader{b: b, bo: bo}, true
}

// tallyExif walks the IFDs of a TIFF block, adds each found item to the job's
// removed list under where, and returns the orientation value (0 when absent).
// It does not change the block. A block that cannot be parsed is reported as
// one unknown block, not as an error, because the rest of the file is still
// checked.
func tallyExif(j *job, tiff []byte, where string) (uint16, error) {
	t, ok := newTIFF(tiff)
	if !ok {
		j.remove(KindUnknownBlock, where+" (unreadable TIFF block)", 1)
		return 0, nil
	}
	orient := uint16(0)
	ifd0 := int(t.bo.Uint32(t.b[4:8]))
	seen := map[int]bool{}
	if err := t.walkIFD(j, ifd0, where+" IFD0", KindUserData, 0, seen, &orient); err != nil {
		return 0, err
	}
	// IFD1 holds the embedded thumbnail. Its offset follows the IFD0 entries.
	next, ok := t.nextIFD(ifd0)
	if ok && next != 0 {
		j.remove(KindThumbnail, where+" IFD1", 1)
	}
	return orient, nil
}

// nextIFD returns the offset stored after the entries of the IFD at off.
func (t tiffReader) nextIFD(off int) (int, bool) {
	if off < 0 || off > len(t.b)-2 {
		return 0, false
	}
	n := int(t.bo.Uint16(t.b[off:]))
	p := off + 2 + n*exifEntrySize
	if p < 0 || p > len(t.b)-4 {
		return 0, false
	}
	return int(t.bo.Uint32(t.b[p:])), true
}

// maxExifDepth bounds sub-IFDs inside sub-IFDs. A camera writes three levels at most.
const maxExifDepth = 8

// walkIFD tallies the entries of one IFD and recurses into the Exif, GPS and
// interoperability sub-IFDs. kind is the default kind for entries of this IFD:
// GPS entries are always GPS data. depth is how many sub-IFDs were entered.
func (t tiffReader) walkIFD(j *job, off int, where string, kind Kind, depth int, seen map[int]bool, orient *uint16) error {
	if depth > maxExifDepth {
		return fmt.Errorf("%w: Exif sub-IFDs nested more than %d levels", ErrLimit, maxExifDepth)
	}
	if seen[off] {
		return nil // a loop in the offsets; the entries were already counted
	}
	seen[off] = true
	if off < 0 || off > len(t.b)-2 {
		j.remove(KindUnknownBlock, where+" (IFD offset outside block)", 1)
		return nil
	}
	n := int(t.bo.Uint16(t.b[off:]))
	if n > maxExifEntries {
		return fmt.Errorf("%w: %d IFD entries", ErrLimit, n)
	}
	end := off + 2 + n*exifEntrySize
	if end > len(t.b) {
		j.remove(KindUnknownBlock, where+" (IFD runs past block)", 1)
		return nil
	}
	for i := 0; i < n; i++ {
		if err := j.tick(); err != nil {
			return err
		}
		e := t.b[off+2+i*exifEntrySize:]
		tag := t.bo.Uint16(e[0:2])
		if tag == tagOrientation {
			// The caller decides whether the orientation is kept or removed.
			if orient != nil && *orient == 0 {
				*orient = t.bo.Uint16(e[8:10])
			}
			continue
		}
		switch tag {
		case tagExifIFD, tagGPSIFD, tagInteropIFD:
			sub := int(t.bo.Uint32(e[8:12]))
			subKind := kind
			if tag == tagGPSIFD {
				subKind = KindGPS
			}
			if err := t.walkIFD(j, sub, where+" sub-IFD", subKind, depth+1, seen, nil); err != nil {
				return err
			}
			continue
		}
		k := kind
		if kind != KindGPS {
			k = exifTagKind(tag)
		}
		j.remove(k, where, 1)
	}
	return nil
}

// exifOrientationOnly builds the smallest valid Exif block that keeps the
// orientation: a little-endian TIFF header and one IFD entry. It is used only
// when the orientation is not 1 (normal), because that orientation is the one a
// viewer cannot recover from pixels alone.
func exifOrientationOnly(orient uint16) []byte {
	b := make([]byte, 0, tiffHeaderSize+2+exifOrientationLen+4)
	b = append(b, 'I', 'I', 42, 0)
	b = binary.LittleEndian.AppendUint32(b, tiffHeaderSize) // IFD0 right after the header
	b = binary.LittleEndian.AppendUint16(b, 1)              // one entry
	b = binary.LittleEndian.AppendUint16(b, tagOrientation)
	b = binary.LittleEndian.AppendUint16(b, 3) // SHORT
	b = binary.LittleEndian.AppendUint32(b, 1) // one value
	b = binary.LittleEndian.AppendUint16(b, orient)
	b = append(b, 0, 0)                        // value padding to four bytes
	b = binary.LittleEndian.AppendUint32(b, 0) // no IFD1
	return b
}

// keepOrientation reports whether an orientation value must be kept: values 2
// to 8 change how the picture is shown, 1 and unknown values do not.
func keepOrientation(orient uint16) bool {
	return orient >= 2 && orient <= 8
}
