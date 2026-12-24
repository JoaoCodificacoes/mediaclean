package clean

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
	"testing"
)

// noTB lets the attack builders use fixture helpers that take a testing.TB.
type noTB struct{ testing.TB }

func (noTB) Helper() {}

// atkZeros streams n zero bytes through a compressor and returns its output, so a
// bomb of many gigabytes never exists in memory.
func atkZeros(n int, open func(*bytes.Buffer) interface {
	Write([]byte) (int, error)
	Close() error
}) []byte {
	var buf bytes.Buffer
	w := open(&buf)
	block := make([]byte, 1<<20)
	for n > 0 {
		k := min(n, len(block))
		if _, err := w.Write(block[:k]); err != nil {
			panic(err)
		}
		n -= k
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

type atkWriter = interface {
	Write([]byte) (int, error)
	Close() error
}

func atkZlibZeros(n int) []byte {
	return atkZeros(n, func(b *bytes.Buffer) atkWriter { w, _ := zlib.NewWriterLevel(b, 9); return w })
}

func atkGzipZeros(n int) []byte {
	return atkZeros(n, func(b *bytes.Buffer) atkWriter { w, _ := gzip.NewWriterLevel(b, 9); return w })
}

func atkDeflateZeros(n int) []byte {
	return atkZeros(n, func(b *bytes.Buffer) atkWriter { w, _ := flate.NewWriter(b, 9); return w })
}

func atkGzip(p []byte) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, 9)
	_, _ = w.Write(p)
	_ = w.Close()
	return b.Bytes()
}

// atkZIP is a deflated archive of n members made by name and body.
func atkZIP(n int, member func(i int) (string, []byte)) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := range n {
		name, body := member(i)
		f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			panic(err)
		}
		_, _ = f.Write(body)
	}
	_ = w.Close()
	return b.Bytes()
}

// zipNested is the shape of 42.zip: n levels of archives with 16 copies each, and a
// 64 MiB file at the bottom.
func zipNested(n int) []byte {
	b := atkZIP(1, func(int) (string, []byte) { return "0.txt", make([]byte, 60<<20) })
	for range n {
		inner := b
		b = atkZIP(16, func(i int) (string, []byte) { return fmt.Sprintf("lib%d.zip", i), inner })
	}
	return b
}

// zipSameEntry: n directory entries that all name the same compressed member.
func zipSameEntry(n int) []byte {
	b := buildZIP([]zipTestEntry{{name: "a", data: make([]byte, 1<<20), method: 8}}, nil, nil)
	at := bytes.Index(b, []byte("PK\x01\x02"))
	end := bytes.LastIndex(b, []byte("PK\x05\x06"))
	entry := append([]byte(nil), b[at:end]...)
	out := append([]byte(nil), b[:at]...)
	for range n {
		out = append(out, entry...)
	}
	eocd := append([]byte(nil), b[end:]...)
	le.PutUint16(eocd[8:], uint16(n))
	le.PutUint16(eocd[10:], uint16(n))
	le.PutUint32(eocd[12:], uint32(n*len(entry)))
	return append(out, eocd...)
}

// zipOverlap: n members with different names that share one compressed block. The data of
// each member starts with a stored block that holds the header of the next member, so every
// header, name, size and checksum is true.
func zipOverlap(n int) []byte {
	plain := make([]byte, 1<<20)
	packed := atkDeflateZeros(len(plain))
	var headers, records [][]byte
	for i := n - 1; i >= 0; i-- {
		b := atkZIPEntry(fmt.Sprintf("%04d", i), plain, packed)
		header := b[:30+4]
		headers = append(headers, header)
		at := bytes.Index(b, []byte("PK\x01\x02"))
		records = append(records, b[at:at+46+4])
		quote := []byte{0, byte(len(header)), 0, ^byte(len(header)), 0xFF}
		plain = append(bytes.Clone(header), plain...)
		packed = append(append(quote, header...), packed...)
	}
	// packed starts with a quote of the first header; the file starts at that header.
	out := packed[5:]
	dir := len(out)
	for i, r := range slices.Backward(records) {
		le.PutUint32(r[42:], uint32((n-1-i)*(5+30+4)))
		out = append(out, r...)
	}
	end := []byte("PK\x05\x06\x00\x00\x00\x00")
	end = le.AppendUint16(le.AppendUint16(end, uint16(n)), uint16(n))
	end = le.AppendUint32(le.AppendUint32(end, uint32(len(out)-dir)), uint32(dir))
	return append(append(out, end...), 0, 0)
}

// atkZIPEntry is an archive with one member whose compressed bytes are given.
func atkZIPEntry(name string, plain, packed []byte) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	m, err := w.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(plain),
		CompressedSize64: uint64(len(packed)), UncompressedSize64: uint64(len(plain))})
	if err == nil {
		_, err = m.Write(packed)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		panic(err)
	}
	return b.Bytes()
}

func zipManyEmpty(n int) []byte {
	return atkZIP(n, func(i int) (string, []byte) { return fmt.Sprintf("d/%d", i), nil })
}

// zipBadGzips: n members that look like gzip, inflate to 60 MiB and then have a
// wrong checksum.
func zipBadGzips(n int) []byte {
	g := atkGzipZeros(60 << 20)
	g[len(g)-5] ^= 0xFF
	return atkZIP(n, func(i int) (string, []byte) { return fmt.Sprintf("%d.gz", i), g })
}

// zipLongNames: an archive of n small archives whose member names are 60000 bytes
// long, each with 200 pictures that report something.
func zipLongNames(n int) []byte {
	pic := ooxPNG("x")
	long := strings.Repeat("n", 60000)
	inner := atkZIP(200, func(i int) (string, []byte) { return fmt.Sprintf("%d.png", i), pic })
	return atkZIP(n, func(i int) (string, []byte) { return fmt.Sprintf("%d%s", i, long), inner })
}

// zipDeep: archives nested n deep.
func zipDeep(n int) []byte {
	b := []byte("end")
	for range n {
		inner := b
		b = atkZIP(1, func(int) (string, []byte) { return "a.zip", inner })
	}
	return b
}

// zipManyDeep: n members, each an archive of 1000 empty members.
func zipManyDeep(n int) []byte {
	inner := zipManyEmpty(1000)
	return atkZIP(n, func(i int) (string, []byte) { return fmt.Sprintf("%d.zip", i), inner })
}

// zipManyTiny: archives of thousands of tiny pictures, each of which is packed again.
func zipManyTiny(n int) []byte {
	svg := atkSVG("", "")
	inner := atkZIP(3000, func(i int) (string, []byte) { return fmt.Sprintf("%d.svg", i), svg })
	return atkZIP(n, func(i int) (string, []byte) { return fmt.Sprintf("%d.zip", i), inner })
}

// zipFalseSizes: a member whose sizes claim 4 GiB.
func zipFalseSizes(int) []byte {
	b := zipManyEmpty(1)
	at := bytes.Index(b, []byte("PK\x01\x02"))
	le.PutUint32(b[at+20:], 0xFFFFFFFE)
	le.PutUint32(b[at+24:], 0xFFFFFFFE)
	return b
}

// zipFalse64: a member whose ZIP64 field claims sizes of 2^62 bytes.
func zipFalse64(int) []byte {
	b := zipManyEmpty(1)
	at := bytes.Index(b, []byte("PK\x01\x02"))
	end := bytes.LastIndex(b, []byte("PK\x05\x06"))
	record := bytes.Clone(b[at:end])
	le.PutUint32(record[20:], 0xFFFFFFFF)
	le.PutUint32(record[24:], 0xFFFFFFFF)
	field := le.AppendUint16(le.AppendUint16(nil, 1), 16)
	field = le.AppendUint64(le.AppendUint64(field, 1<<62), 1<<62)
	name := 46 + int(le.Uint16(record[28:]))
	le.PutUint16(record[30:], uint16(len(field)))
	record = append(record[:name:name], field...)
	eocd := bytes.Clone(b[end:])
	le.PutUint32(eocd[12:], uint32(len(record)))
	return slices.Concat(b[:at], record, eocd)
}

func gzipMembers(n int) []byte { return bytes.Repeat(atkGzip(nil), n) }

func gzipBomb(n int) []byte { return atkGzipZeros(n << 20) }

// gzipNested: a gzip file in a gzip file, n deep.
func gzipNested(n int) []byte {
	b := atkGzipZeros(60 << 20)
	for range n {
		b = atkGzip(b)
	}
	return b
}

// gzipLongHeader: a name field of n bytes that never ends.
func gzipLongHeader(n int) []byte {
	return append([]byte{0x1F, 0x8B, 8, 8, 0, 0, 0, 0, 0, 255}, bytes.Repeat([]byte{'a'}, n)...)
}

// atkTARHeader is one ustar header with a correct checksum.
func atkTARHeader(name string, typ byte, size int64, edit func(h []byte)) []byte {
	h := make([]byte, 512)
	copy(h, name)
	copy(h[100:], "0000644\x000000000\x000000000\x00")
	copy(h[124:], fmt.Sprintf("%011o\x00", size))
	copy(h[136:], "00000000000\x00")
	h[156] = typ
	copy(h[257:], "ustar\x0000")
	if edit != nil {
		edit(h)
	}
	copy(h[148:], "        ")
	sum := 0
	for _, c := range h {
		sum += int(c)
	}
	copy(h[148:], fmt.Sprintf("%06o\x00 ", sum))
	return h
}

func tarManyEmpty(n int) []byte {
	return append(bytes.Repeat(atkTARHeader("a", '0', 0, nil), n), make([]byte, 1024)...)
}

// tarSparseBomb: an old GNU sparse member that claims n MiB and stores nothing.
func tarSparseBomb(n int) []byte {
	h := atkTARHeader("s", 'S', 0, func(h []byte) {
		copy(h[257:], "ustar  \x00")
		copy(h[483:], fmt.Sprintf("%011o\x00", int64(n)<<20))
	})
	return append(h, make([]byte, 1024)...)
}

// tarSparseMap: a sparse member with n extension blocks of 21 empty regions.
func tarSparseMap(n int) []byte {
	h := atkTARHeader("s", 'S', 0, func(h []byte) {
		copy(h[257:], "ustar  \x00")
		h[482] = 1
		copy(h[483:], fmt.Sprintf("%011o\x00", 512))
	})
	ext := bytes.Repeat([]byte("00000000000\x0000000000000\x00"), 21)
	ext = append(ext, 1, 0, 0, 0, 0, 0, 0, 0)
	h = append(h, bytes.Repeat(ext, n)...)
	h[len(h)-8] = 0
	return append(h, make([]byte, 1024)...)
}

// tarPAX: a PAX header with n records.
func tarPAX(n int) []byte {
	body := bytes.Repeat([]byte("9 a.b=cd\n"), n)
	h := append(atkTARHeader("x", 'x', int64(len(body)), nil), body...)
	h = append(h, make([]byte, (512-len(body)%512)%512)...)
	return append(append(h, atkTARHeader("a", '0', 0, nil)...), make([]byte, 1024)...)
}

// tarLinks: n symlinks in deep directories, each checked against the others.
func tarLinks(n int) []byte {
	var b []byte
	for i := range n {
		b = append(b, atkTARHeader(fmt.Sprintf("d%d/l", i), '2', 0, func(h []byte) {
			copy(h[157:], fmt.Sprintf("../d%d/l", i+1))
		})...)
	}
	return append(b, make([]byte, 1024)...)
}

func archiveAttacks() []attack {
	return []attack{
		{name: "zip-nested-42", n: 4, build: zipNested, refuse: ErrLimit},
		{name: "zip-same-entry", n: 10000, build: zipSameEntry, refuse: ErrMalformed},
		{name: "zip-overlap", n: 250, build: zipOverlap, refuse: ErrMalformed},
		{name: "zip-many-empty", n: 60000, build: zipManyEmpty},
		{name: "zip-bad-gzips", n: 300, build: zipBadGzips},
		{name: "zip-long-names", n: 100, build: zipLongNames},
		{name: "zip-deep", n: 100, build: zipDeep, refuse: ErrLimit},
		{name: "zip-many-tiny", n: 40, build: zipManyTiny},
		{name: "zip-many-deep", n: 400, build: zipManyDeep},
		{name: "zip-false-sizes", build: zipFalseSizes, refuse: ErrMalformed},
		{name: "zip-false-zip64", build: zipFalse64},
		{name: "gzip-members", n: 60000, build: gzipMembers},
		{name: "gzip-bomb", n: 256, build: gzipBomb, refuse: ErrLimit},
		{name: "gzip-nested", n: 10, build: gzipNested},
		{name: "gzip-long-header", n: 1 << 22, build: gzipLongHeader, refuse: ErrMalformed},
		{name: "tar-many-empty", n: 20000, build: tarManyEmpty},
		{name: "tar-sparse-bomb", n: 1 << 12, build: tarSparseBomb, refuse: ErrLimit},
		{name: "tar-sparse-map", n: 20000, build: tarSparseMap},
		{name: "tar-pax-records", n: 200000, build: tarPAX},
		{name: "tar-links", n: 20000, build: tarLinks},
	}
}
