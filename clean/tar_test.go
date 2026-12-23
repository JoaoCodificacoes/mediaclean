package clean

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"
)

// The TAR tests build inputs with archive/tar (the standard library writer) and
// read the output with archive/tar, so expected names, modes, sizes and bytes
// never come from this package's own parser.

// tarMember is one member for the test archives.
type tarMember struct {
	hdr  tar.Header
	body []byte
}

// buildTAR writes members with the given format and returns the archive bytes.
func buildTAR(t *testing.T, format tar.Format, members ...tarMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, m := range members {
		m.hdr.Format = format
		if m.hdr.Typeflag == 0 {
			m.hdr.Typeflag = tar.TypeReg
		}
		if m.hdr.Typeflag == tar.TypeReg {
			m.hdr.Size = int64(len(m.body))
		}
		if err := w.WriteHeader(&m.hdr); err != nil {
			t.Fatalf("WriteHeader %q: %v", m.hdr.Name, err)
		}
		if m.hdr.Typeflag == tar.TypeReg {
			if _, err := w.Write(m.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// readTARBytes lists the members of an archive read by archive/tar, with their
// contents. It fails the test on any read error.
type tarRead struct {
	hdr  *tar.Header
	body []byte
}

func readTARBytes(t *testing.T, data []byte) []tarRead {
	t.Helper()
	r := tar.NewReader(bytes.NewReader(data))
	var out []tarRead
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("archive/tar rejected the output: %v", err)
		}
		body, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("archive/tar body of %q: %v", h.Name, err)
		}
		out = append(out, tarRead{hdr: h, body: body})
	}
	return out
}

// TestTARRemovesOwnerTimesAndPAX checks owner names, ids, times and PAX
// records with canaries are gone, and the names and bytes are unchanged.
func TestTARRemovesOwnerTimesAndPAX(t *testing.T) {
	when := time.Date(2019, 5, 4, 3, 2, 1, 0, time.UTC)
	in := buildTAR(t, tar.FormatPAX,
		tarMember{hdr: tar.Header{Name: "docs/notes.txt", Mode: 0640, Uid: 1234, Gid: 5678,
			Uname: "CANARY7731user", Gname: "CANARY7731group", ModTime: when,
			PAXRecords: map[string]string{"SCHILY.xattr.user.tag": "CANARY7731xattr", "comment": "CANARY7731comment"}},
			body: []byte("plain text body")},
		tarMember{hdr: tar.Header{Name: "bin/run.sh", Mode: 0755, Uid: 1, Uname: "CANARY7731who", ModTime: when},
			body: []byte("#!/bin/sh\n")},
	)
	res := mustClean(t, in, Options{})
	for _, canary := range []string{"CANARY7731user", "CANARY7731group", "CANARY7731xattr", "CANARY7731comment", "CANARY7731who"} {
		if bytes.Contains(res.Data, []byte(canary)) {
			t.Fatalf("%s survived", canary)
		}
	}
	got := readTARBytes(t, res.Data)
	if len(got) != 2 {
		t.Fatalf("members = %d, want 2", len(got))
	}
	if got[0].hdr.Name != "docs/notes.txt" || string(got[0].body) != "plain text body" || got[0].hdr.Mode != 0640 {
		t.Fatalf("first member changed: %+v %q", got[0].hdr, got[0].body)
	}
	for _, m := range got {
		if m.hdr.Devmajor != 0 || m.hdr.Devminor != 0 {
			t.Fatalf("device numbers kept: %+v", m.hdr)
		}
		if m.hdr.Uid != 0 || m.hdr.Gid != 0 || m.hdr.Uname != "" || m.hdr.Gname != "" || m.hdr.ModTime.Unix() != 0 {
			t.Fatalf("owner or time kept: %+v", m.hdr)
		}
	}
	if _, ok := findKind(res.Report.Removed, KindDevice); !ok {
		t.Fatal("owner removal not reported")
	}
	if _, ok := findKind(res.Report.Removed, KindDates); !ok {
		t.Fatal("time removal not reported")
	}
}

// TestTARLongNames checks names and link targets longer than the ustar fields
// survive through a PAX path record, and the output reads back.
func TestTARLongNames(t *testing.T) {
	long := strings.Repeat("d/", 70) + "file-with-a-long-name.txt"
	linkTarget := strings.Repeat("t/", 60) + "target"
	in := buildTAR(t, tar.FormatGNU,
		tarMember{hdr: tar.Header{Name: long}, body: []byte("long")},
		tarMember{hdr: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: linkTarget}},
	)
	res := mustClean(t, in, Options{})
	got := readTARBytes(t, res.Data)
	if len(got) != 2 || got[0].hdr.Name != long || string(got[0].body) != "long" {
		t.Fatalf("long name changed: %+v", got)
	}
	if got[1].hdr.Linkname != linkTarget {
		t.Fatalf("long link target changed: %q", got[1].hdr.Linkname)
	}
}

// TestTARSparseExpanded checks an old GNU sparse member is written as a regular
// file with the same content (holes as zeros), and that the sparse structure is
// reported.
func TestTARSparseExpanded(t *testing.T) {
	stored := []byte("ABCDEFGH")
	realsize := int64(20)
	block := make([]byte, tarBlock)
	copy(block[0:100], "sparse.bin")
	putTAROctal(block[100:108], 0644, 7)
	putTAROctal(block[124:136], int64(len(stored)), 11)
	copy(block[257:265], "ustar  \x00")
	block[156] = 'S'
	// Sparse map: two regions. Offset 0 holds "ABCD", offset 16 holds "EFGH".
	putTAROctal(block[386:398], 0, 11)
	putTAROctal(block[398:410], 4, 11)
	putTAROctal(block[410:422], 16, 11)
	putTAROctal(block[422:434], 4, 11)
	putTAROctal(block[483:495], realsize, 11)
	setTARChecksum(block)
	in := append([]byte(nil), block...)
	in = append(in, stored...)
	in = append(in, make([]byte, tarBlock-len(stored))...)
	in = append(in, make([]byte, 2*tarBlock)...)
	res := mustClean(t, in, Options{})
	if _, ok := findKind(res.Report.Removed, KindStructure); !ok {
		t.Fatalf("sparse rewrite not reported: %+v", res.Report.Removed)
	}
	got := readTARBytes(t, res.Data)
	if len(got) != 1 {
		t.Fatalf("members = %d", len(got))
	}
	want := append([]byte("ABCD"), make([]byte, 12)...)
	want = append(want, []byte("EFGH")...)
	if !bytes.Equal(got[0].body, want) {
		t.Fatalf("content = %q, want %q", got[0].body, want)
	}
}

// TestTARTrailingBytesDropped checks bytes after the end-of-archive blocks are
// removed and reported.
func TestTARTrailingBytesDropped(t *testing.T) {
	in := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "a"}, body: []byte("x")})
	in = append(in, []byte("CANARY7731 after the end")...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("bytes after the end survived")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); !ok {
		t.Fatal("trailing bytes not reported")
	}
}

// TestTARMemberCleaned checks a PNG member is cleaned as a file of its own: its
// tEXt canary is gone from the archive.
func TestTARMemberCleaned(t *testing.T) {
	pngData := tinyPNGWithText(t, "CANARY7731png")
	in := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "img/pic.png"}, body: pngData})
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731png")) {
		t.Fatal("PNG member text survived")
	}
	got := readTARBytes(t, res.Data)
	if len(got) != 1 {
		t.Fatalf("members = %d", len(got))
	}
	if _, err := png.Decode(bytes.NewReader(got[0].body)); err != nil {
		t.Fatalf("cleaned PNG member does not decode: %v", err)
	}
}

// TestTARUnknownMemberKept checks a member of an unsupported type is kept byte
// for byte and listed under Kept.
func TestTARUnknownMemberKept(t *testing.T) {
	in := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "notes.unknownext"}, body: []byte("CANARY7731kept")})
	res := mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte("CANARY7731kept")) {
		t.Fatal("unknown member was not kept byte for byte")
	}
	if _, ok := findKind(res.Report.Kept, KindUnknownBlock); !ok {
		t.Fatalf("kept member not listed: %+v", res.Report.Kept)
	}
}

// TestTARIdempotent checks Clean(Clean(x)) == Clean(x) and an empty second report.
func TestTARIdempotent(t *testing.T) {
	in := buildTAR(t, tar.FormatPAX,
		tarMember{hdr: tar.Header{Name: "a/b", Uname: "CANARY7731"}, body: []byte("one")},
		tarMember{hdr: tar.Header{Name: "c", Typeflag: tar.TypeSymlink, Linkname: "a/b"}},
	)
	first := mustClean(t, in, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("second clean changed the output")
	}
	if len(second.Report.Removed) != 0 {
		t.Fatalf("second clean removed %+v", second.Report.Removed)
	}
}

// TestTARSymlinkInsideAllowed checks a symbolic link that stays inside the
// archive is kept.
func TestTARSymlinkInsideAllowed(t *testing.T) {
	in := buildTAR(t, tar.FormatUSTAR,
		tarMember{hdr: tar.Header{Name: "a/x"}, body: []byte("x")},
		tarMember{hdr: tar.Header{Name: "a/link", Typeflag: tar.TypeSymlink, Linkname: "../a/x"}},
	)
	res := mustClean(t, in, Options{})
	got := readTARBytes(t, res.Data)
	if len(got) != 2 || got[1].hdr.Linkname != "../a/x" {
		t.Fatalf("symlink changed: %+v", got)
	}
}

// TestTARRefusals checks each unsafe archive is refused with ErrMalformed or
// ErrUnsupported, and never passed through.
func TestTARRefusals(t *testing.T) {
	cases := map[string][]byte{
		"parent traversal": buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "../evil"}, body: []byte("x")}),
		"absolute name":    buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "/etc/evil"}, body: []byte("x")}),
		"symlink escapes": buildTAR(t, tar.FormatUSTAR,
			tarMember{hdr: tar.Header{Name: "a/l", Typeflag: tar.TypeSymlink, Linkname: "../../outside"}}),
		"absolute symlink": buildTAR(t, tar.FormatUSTAR,
			tarMember{hdr: tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}}),
		"hard link without target": buildTAR(t, tar.FormatUSTAR,
			tarMember{hdr: tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: "missing"}}),
		"member through symlink": buildTAR(t, tar.FormatUSTAR,
			tarMember{hdr: tar.Header{Name: "d", Typeflag: tar.TypeSymlink, Linkname: "elsewhere"}},
			tarMember{hdr: tar.Header{Name: "d/x"}, body: []byte("x")}),
		"duplicate names disagree": buildTAR(t, tar.FormatUSTAR,
			tarMember{hdr: tar.Header{Name: "same"}, body: []byte("one")},
			tarMember{hdr: tar.Header{Name: "same"}, body: []byte("two")}),
		"garbage": []byte(strings.Repeat("junk-not-tar", 60)),
	}
	for name, data := range cases {
		_, err := Clean(context.Background(), data, Options{})
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: untyped error %v", name, err)
		}
	}
}

// TestTARIdenticalDuplicatesAllowed checks two identical entries with one name
// are kept, in order.
func TestTARIdenticalDuplicatesAllowed(t *testing.T) {
	in := buildTAR(t, tar.FormatUSTAR,
		tarMember{hdr: tar.Header{Name: "same"}, body: []byte("one")},
		tarMember{hdr: tar.Header{Name: "same"}, body: []byte("one")},
	)
	res := mustClean(t, in, Options{})
	if got := readTARBytes(t, res.Data); len(got) != 2 {
		t.Fatalf("members = %d, want 2", len(got))
	}
}

// TestTARChecksumRefused checks a damaged header checksum is refused.
func TestTARChecksumRefused(t *testing.T) {
	in := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "a"}, body: []byte("x")})
	in[10] ^= 0x01
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("damaged header: %v", err)
	}
}

// TestTARPAXSparseRefused checks PAX sparse records are refused, not passed on.
func TestTARPAXSparseRefused(t *testing.T) {
	// archive/tar drops GNU.sparse keys when writing, so the PAX header is built
	// here: one 'x' header with a sparse record, then a regular member.
	rec := []byte(paxLine("GNU.sparse.major", "1") + paxLine("GNU.sparse.minor", "0"))
	in := appendTARBlock(nil, "PaxHeader", "", 0644, 'x', "", int64(len(rec)))
	in = appendTARData(in, rec)
	in = appendTARBlock(in, "s", "", 0644, '0', "", 1)
	in = appendTARData(in, []byte("x"))
	in = append(in, make([]byte, 2*tarBlock)...)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("PAX sparse: %v", err)
	}
}

// TestTARDetect checks the signature: a TAR header is recognised, other data is
// not.
func TestTARDetect(t *testing.T) {
	in := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "a"}, body: []byte("x")})
	if !detectTAR(in) {
		t.Fatal("TAR archive not detected")
	}
	for name, data := range map[string][]byte{
		"text":  []byte(strings.Repeat("plain text line\n", 40)),
		"zero":  make([]byte, 1024),
		"short": []byte("ustar"),
	} {
		if detectTAR(data) {
			t.Errorf("%s detected as TAR", name)
		}
	}
}

// TestTARSparseOverlapRefused checks a sparse map whose regions overlap, or run
// backwards, is refused: the expansion would otherwise be ambiguous.
func TestTARSparseOverlapRefused(t *testing.T) {
	block := make([]byte, tarBlock)
	copy(block[0:100], "overlap.bin")
	putTAROctal(block[100:108], 0644, 7)
	putTAROctal(block[124:136], 8, 11)
	copy(block[257:265], "ustar  \x00")
	block[156] = 'S'
	putTAROctal(block[386:398], 0, 11)
	putTAROctal(block[398:410], 4, 11)
	putTAROctal(block[410:422], 2, 11) // starts inside the first region
	putTAROctal(block[422:434], 4, 11)
	putTAROctal(block[483:495], 20, 11)
	setTARChecksum(block)
	in := append(append([]byte(nil), block...), make([]byte, tarBlock)...)
	in = append(in, make([]byte, 2*tarBlock)...)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("overlapping sparse map: %v", err)
	}
}

// TestTARSpecialFilesRefused checks a character device, a block device and a
// FIFO are refused with a typed error. Their device numbers would otherwise be
// changed silently, and the file would no longer describe the same device.
func TestTARSpecialFilesRefused(t *testing.T) {
	cases := map[string]tar.Header{
		"character device": {Typeflag: tar.TypeChar, Name: "dev/tty1", Devmajor: 1, Devminor: 3, Mode: 0600},
		"block device":     {Typeflag: tar.TypeBlock, Name: "dev/sda", Devmajor: 8, Devminor: 0, Mode: 0660},
		"FIFO":             {Typeflag: tar.TypeFifo, Name: "pipe", Mode: 0644},
	}
	for name, hdr := range cases {
		t.Run(name, func(t *testing.T) {
			in := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: hdr})
			if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("%s: err = %v, want ErrUnsupported", name, err)
			}
		})
	}
}
