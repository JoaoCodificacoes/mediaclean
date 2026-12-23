package clean

import (
	"fmt"
	"strconv"
	"strings"
)

// tarMaxOctalSize is the largest size an octal size field holds (11 digits).
// A larger member gets a PAX size record instead.
const tarMaxOctalSize = 1<<33 - 1

// writeTAR writes the entries as a POSIX ustar archive with fixed headers: owner
// ids and names are empty, times and device numbers are zero, the checksum is
// computed, and the padding bytes are zero. A name or link target that does not
// fit the ustar fields gets a PAX path or linkpath record, and a size that does
// not fit gets a PAX size record. The archive ends with two zero blocks and is
// padded to the default record size of 10240 bytes.
func writeTAR(entries []tarEntry) ([]byte, error) {
	var out []byte
	for _, e := range entries {
		size := int64(len(e.data))
		if e.typ != '0' {
			size = 0
		}
		var recs []string
		prefix, base, fits := splitTARName(e.name)
		if !fits {
			recs = append(recs, paxLine("path", e.name))
		}
		link := e.linkname
		if (e.typ == '1' || e.typ == '2') && len(link) > 100 {
			recs = append(recs, paxLine("linkpath", link))
			link = link[:100]
		}
		sizeField := size
		if size > tarMaxOctalSize {
			recs = append(recs, paxLine("size", strconv.FormatInt(size, 10)))
			sizeField = 0
		}
		if len(recs) > 0 {
			rec := []byte(strings.Join(recs, ""))
			out = appendTARBlock(out, "PaxHeader", "", 0644, 'x', "", int64(len(rec)))
			out = appendTARData(out, rec)
		}
		out = appendTARBlock(out, base, prefix, e.mode, e.typ, link, sizeField)
		if e.typ == '0' {
			out = appendTARData(out, e.data)
		}
	}
	out = append(out, make([]byte, 2*tarBlock)...)
	out = append(out, make([]byte, roundUp(int64(len(out)), tarRecord)-int64(len(out)))...)
	return out, nil
}

// appendTARBlock writes one ustar header block for a member of the given size.
// Owner ids, user and group names, times and device numbers are zero.
func appendTARBlock(out []byte, name, prefix string, mode int64, typ byte, link string, size int64) []byte {
	h := make([]byte, tarBlock)
	copy(h[0:100], name)
	putTAROctal(h[100:108], mode, 7)
	putTAROctal(h[108:116], 0, 7)
	putTAROctal(h[116:124], 0, 7)
	putTAROctal(h[124:136], size, 11)
	putTAROctal(h[136:148], 0, 11)
	h[156] = typ
	copy(h[157:257], link)
	copy(h[257:263], "ustar\x00")
	copy(h[263:265], "00")
	putTAROctal(h[329:337], 0, 7)
	putTAROctal(h[337:345], 0, 7)
	copy(h[345:500], prefix)
	setTARChecksum(h)
	return append(out, h...)
}

// appendTARData writes the data of a member or PAX header, padded with zeros to
// the block size.
func appendTARData(out, data []byte) []byte {
	out = append(out, data...)
	return append(out, make([]byte, roundUp(int64(len(data)), tarBlock)-int64(len(data)))...)
}

// setTARChecksum writes the checksum of a header block: the sum of its bytes
// with the checksum field read as spaces, as six octal digits, NUL and space.
func setTARChecksum(h []byte) {
	for i := 148; i < 156; i++ {
		h[i] = ' '
	}
	sum := 0
	for _, c := range h {
		sum += int(c)
	}
	copy(h[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

// putTAROctal writes v as octal, zero padded to digits, followed by a NUL. The
// field must be digits+1 bytes long.
func putTAROctal(field []byte, v int64, digits int) {
	s := strconv.FormatInt(v, 8)
	if len(s) < digits {
		s = strings.Repeat("0", digits-len(s)) + s
	}
	copy(field, s)
	field[digits] = 0
}

// paxLine returns one PAX record "length key=value LF". The length counts the
// whole record, including its own digits.
func paxLine(key, val string) string {
	body := " " + key + "=" + val + "\n"
	total := len(body)
	for {
		next := len(strconv.Itoa(total)) + len(body)
		if next == total {
			break
		}
		total = next
	}
	return strconv.Itoa(total) + body
}

// splitTARName returns the prefix and base name of a ustar header. It splits at
// a slash so that the prefix holds at most 155 bytes and the base name at most
// 100. fits is false when no split works; the base then holds the first 100
// bytes and the full name goes in a PAX record.
func splitTARName(name string) (prefix, base string, fits bool) {
	if len(name) <= 100 {
		return "", name, true
	}
	for i := len(name) - 1; i > 0; i-- {
		if name[i] != '/' {
			continue
		}
		p, b := name[:i], name[i+1:]
		if len(p) <= 155 && len(b) > 0 && len(b) <= 100 {
			return p, b, true
		}
	}
	return "", name[:100], false
}
