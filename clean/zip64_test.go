package clean

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"testing"
)

// The ZIP64 tests read their outputs with archive/zip, the standard library
// reader, so the expected names, sizes and contents do not come from this package.

// zip64Member is one member of a hand-built ZIP64 archive.
type zip64Member struct {
	name string
	body []byte
}

// buildZIP64 writes an archive whose sizes and offsets are all in ZIP64 extra
// fields, as writers do for a member that is large: the 32-bit fields hold the
// sentinel 0xFFFFFFFF and the end-of-directory count is 0xFFFF. gap bytes are
// inserted between the central directory and the ZIP64 record when gap > 0.
func buildZIP64(t *testing.T, comment string, gap int, members ...zip64Member) []byte {
	t.Helper()
	var out bytes.Buffer
	offsets := make([]int64, len(members))
	for i, m := range members {
		offsets[i] = int64(out.Len())
		crc := crc32.ChecksumIEEE(m.body)
		var h bytes.Buffer
		binary.Write(&h, binary.LittleEndian, uint32(0x04034b50))
		binary.Write(&h, binary.LittleEndian, uint16(45))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, crc)
		binary.Write(&h, binary.LittleEndian, uint32(len(m.body)))
		binary.Write(&h, binary.LittleEndian, uint32(len(m.body)))
		binary.Write(&h, binary.LittleEndian, uint16(len(m.name)))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		h.WriteString(m.name)
		out.Write(h.Bytes())
		out.Write(m.body)
	}
	cdStart := out.Len()
	for i, m := range members {
		crc := crc32.ChecksumIEEE(m.body)
		var extra bytes.Buffer
		binary.Write(&extra, binary.LittleEndian, uint16(0x0001))
		binary.Write(&extra, binary.LittleEndian, uint16(24))
		binary.Write(&extra, binary.LittleEndian, uint64(len(m.body)))
		binary.Write(&extra, binary.LittleEndian, uint64(len(m.body)))
		binary.Write(&extra, binary.LittleEndian, uint64(offsets[i]))
		var h bytes.Buffer
		binary.Write(&h, binary.LittleEndian, uint32(0x02014b50))
		binary.Write(&h, binary.LittleEndian, uint16(45))
		binary.Write(&h, binary.LittleEndian, uint16(45))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, crc)
		binary.Write(&h, binary.LittleEndian, uint32(0xFFFFFFFF))
		binary.Write(&h, binary.LittleEndian, uint32(0xFFFFFFFF))
		binary.Write(&h, binary.LittleEndian, uint16(len(m.name)))
		binary.Write(&h, binary.LittleEndian, uint16(extra.Len()))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint16(0))
		binary.Write(&h, binary.LittleEndian, uint32(0))
		binary.Write(&h, binary.LittleEndian, uint32(0xFFFFFFFF))
		h.WriteString(m.name)
		h.Write(extra.Bytes())
		out.Write(h.Bytes())
	}
	cdEnd := out.Len()
	cdSize := cdEnd - cdStart
	out.Write(make([]byte, gap))
	z64 := out.Len()
	// ZIP64 end of central directory record, 44 bytes after the 12-byte prefix.
	binary.Write(&out, binary.LittleEndian, uint32(0x06064b50))
	binary.Write(&out, binary.LittleEndian, uint64(44))
	binary.Write(&out, binary.LittleEndian, uint16(45))
	binary.Write(&out, binary.LittleEndian, uint16(45))
	binary.Write(&out, binary.LittleEndian, uint32(0))
	binary.Write(&out, binary.LittleEndian, uint32(0))
	binary.Write(&out, binary.LittleEndian, uint64(len(members)))
	binary.Write(&out, binary.LittleEndian, uint64(len(members)))
	binary.Write(&out, binary.LittleEndian, uint64(cdSize))
	binary.Write(&out, binary.LittleEndian, uint64(cdStart))
	// ZIP64 locator.
	binary.Write(&out, binary.LittleEndian, uint32(0x07064b50))
	binary.Write(&out, binary.LittleEndian, uint32(0))
	binary.Write(&out, binary.LittleEndian, uint64(z64))
	binary.Write(&out, binary.LittleEndian, uint32(1))
	// End of central directory record, with sentinels.
	binary.Write(&out, binary.LittleEndian, uint32(0x06054b50))
	binary.Write(&out, binary.LittleEndian, uint16(0))
	binary.Write(&out, binary.LittleEndian, uint16(0))
	binary.Write(&out, binary.LittleEndian, uint16(0xFFFF))
	binary.Write(&out, binary.LittleEndian, uint16(0xFFFF))
	binary.Write(&out, binary.LittleEndian, uint32(0xFFFFFFFF))
	binary.Write(&out, binary.LittleEndian, uint32(0xFFFFFFFF))
	binary.Write(&out, binary.LittleEndian, uint16(len(comment)))
	out.WriteString(comment)
	return out.Bytes()
}

// readZIPStd reads an archive with archive/zip and returns each member's name and
// content. It fails the test if the reader rejects the archive.
func readZIPStd(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("archive/zip rejects the output: %v", err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		got[f.Name] = string(b)
	}
	return got
}

// TestZIP64SentinelsAndExtraFieldsRead checks an archive whose sizes and offsets
// are in ZIP64 extra fields is read and cleaned, and the output is a readable
// archive with the same members.
func TestZIP64SentinelsAndExtraFieldsRead(t *testing.T) {
	in := buildZIP64(t, "CANARY7731 archive comment", 0,
		zip64Member{"a.txt", []byte("first member text")},
		zip64Member{"dir/b.txt", []byte("second member text")})
	res := mustClean(t, in, Options{})
	if res.Format != FormatZIP {
		t.Fatalf("format = %s, want ZIP", res.Format)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("archive comment survived")
	}
	got := readZIPStd(t, res.Data)
	want := map[string]string{"a.txt": "first member text", "dir/b.txt": "second member text"}
	for name, body := range want {
		if got[name] != body {
			t.Fatalf("member %s = %q, want %q", name, got[name], body)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d members, want %d", len(got), len(want))
	}
}

// TestZIP64ManyMembersWritten checks an archive with more members than fit in the
// 16-bit count is read, and written with the ZIP64 end records, and the members
// read back the same.
func TestZIP64ManyMembersWritten(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	const n = 65536 + 5
	for i := 0; i < n; i++ {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("m/%05d.txt", i)})
		if err != nil {
			t.Fatal(err)
		}
		if i == 7 {
			w.Write([]byte("seven"))
		}
	}
	zw.SetComment("CANARY7731 comment")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	in := buf.Bytes()
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("archive comment survived")
	}
	// The output carries the ZIP64 locator (signature 0x07064b50) before its end record.
	if !bytes.Contains(res.Data, []byte{0x50, 0x4b, 0x06, 0x07}) {
		t.Fatal("output has no ZIP64 locator")
	}
	got := readZIPStd(t, res.Data)
	if len(got) != n {
		t.Fatalf("%d members, want %d", len(got), n)
	}
	if got["m/00007.txt"] != "seven" {
		t.Fatalf("member 7 = %q", got["m/00007.txt"])
	}
}

// TestZIP64BadRecordRefused checks a ZIP64 record without its signature is
// refused as malformed.
func TestZIP64BadRecordRefused(t *testing.T) {
	in := buildZIP64(t, "", 0, zip64Member{"a.txt", []byte("x")})
	recOff := len(in) - 22 - 20 - 56
	binary.LittleEndian.PutUint32(in[recOff:], 0)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestZIP64GapRefused checks a ZIP64 record that is not directly after the central
// directory is refused as unsupported, not read with the gap treated as data.
func TestZIP64GapRefused(t *testing.T) {
	in := buildZIP64(t, "", 4, zip64Member{"a.txt", []byte("x")})
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestZIP64LocalSizeMismatchRefused checks a member whose ZIP64 size in the
// central directory disagrees with its local header is refused as malformed.
func TestZIP64LocalSizeMismatchRefused(t *testing.T) {
	in := buildZIP64(t, "", 0, zip64Member{"a.txt", []byte("0123456789")})
	// The central entry's extra field is id 0x0001, size 24, then usize, csize, offset.
	// Change the uncompressed size there so it no longer matches the local header.
	marker := []byte{0x01, 0x00, 0x18, 0x00}
	i := bytes.Index(in, marker)
	if i < 0 {
		t.Fatal("no ZIP64 extra field in the built archive")
	}
	binary.LittleEndian.PutUint64(in[i+4:], 11)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestZIPLocalSizeDisagreesWithDirectoryRefused checks a local header whose size
// disagrees with its central directory entry is refused, even when the directory
// entry matches the data. Only the local header is wrong here.
func TestZIPLocalSizeDisagreesWithDirectoryRefused(t *testing.T) {
	in := buildZIP64(t, "", 0, zip64Member{"a.txt", []byte("0123456789")})
	// The local header of the first member starts at offset 0; its uncompressed
	// size is the 32-bit field at offset 22. It is set to 11, the directory keeps 10.
	binary.LittleEndian.PutUint32(in[22:], 11)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}
