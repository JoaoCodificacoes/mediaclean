package clean

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// The gzip tests build inputs with compress/gzip and read the output with
// compress/gzip, so the expected header fields and content are the standard
// library's, not this package's.

// gzipOf compresses plain with the given header, as one member or several.
func gzipOf(t *testing.T, h gzip.Header, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Header = h
	if _, err := zw.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// gunzipAll reads a gzip file with compress/gzip, including every member, and
// returns its header and content.
func gunzipAll(t *testing.T, data []byte) (gzip.Header, []byte) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("compress/gzip rejects the output: %v", err)
	}
	h := zr.Header
	body, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("compress/gzip stream: %v", err)
	}
	return h, body
}

// TestGzipHeaderFieldsRemoved checks name, comment, time, platform byte and
// extra field are removed and reported, and the content inside is cleaned.
func TestGzipHeaderFieldsRemoved(t *testing.T) {
	h := gzip.Header{
		Name:    "CANARY7731name.png",
		Comment: "CANARY7731comment",
		ModTime: time.Unix(1700000000, 0),
		OS:      3,
		Extra:   []byte("CANARY7731extra"),
	}
	in := gzipOf(t, h, tinyPNGWithText(t, "CANARY7731png"))
	res := mustClean(t, in, Options{})
	if res.Format != FormatGZIP {
		t.Fatalf("format = %s, want GZIP", res.Format)
	}
	// The header is stored as is, so the raw bytes show whether it kept a canary.
	// The PNG is compressed, so its canary is checked after decompressing.
	if bytes.Contains(res.Data, []byte("CANARY7731name")) || bytes.Contains(res.Data, []byte("CANARY7731comment")) ||
		bytes.Contains(res.Data, []byte("CANARY7731extra")) {
		t.Fatal("a header canary survived in the gzip output")
	}
	got, body := gunzipAll(t, res.Data)
	if bytes.Contains(body, []byte("CANARY7731png")) {
		t.Fatal("the PNG text inside the gzip survived")
	}
	if got.Name != "" || got.Comment != "" || !got.ModTime.IsZero() || got.OS != 255 || len(got.Extra) != 0 {
		t.Fatalf("header kept: %+v", got)
	}
	if len(body) == 0 || !bytes.HasPrefix(body, []byte("\x89PNG")) {
		t.Fatal("content is not the cleaned PNG")
	}
	for _, kind := range []Kind{KindProvenance, KindComment, KindDates, KindDevice, KindUnknownBlock} {
		if _, ok := findKind(res.Report.Removed, kind); !ok {
			t.Errorf("gzip field of kind %s not reported", kind)
		}
	}
}

// TestGzipMembersAndTrailingBytes checks several members are read as one stream
// and written as one, and bytes after the last member are dropped and reported.
func TestGzipMembersAndTrailingBytes(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><rect width="2" height="2"/></svg>`)
	in := append(gzipOf(t, gzip.Header{}, svg[:20]), gzipOf(t, gzip.Header{}, svg[20:])...)
	in = append(in, []byte("CANARY7731 tail")...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("trailing bytes survived")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); !ok {
		t.Fatal("trailing bytes not reported")
	}
	_, body := gunzipAll(t, res.Data)
	if !bytes.HasPrefix(body, []byte("<svg")) || !bytes.Contains(body, []byte("<rect")) {
		t.Fatalf("members not joined into the SVG: %q", body)
	}
}

// TestGzipTarGzCleaned checks a tar.gz is detected as TAR.GZ and the archive
// inside is cleaned.
func TestGzipTarGzCleaned(t *testing.T) {
	tarData := buildTAR(t, tar.FormatUSTAR, tarMember{hdr: tar.Header{Name: "a.txt", Uname: "CANARY7731user"}, body: []byte("x")})
	in := gzipOf(t, gzip.Header{Name: "CANARY7731.tar"}, tarData)
	res := mustClean(t, in, Options{})
	if res.Format != FormatTARGZ {
		t.Fatalf("format = %s, want TAR.GZ", res.Format)
	}
	_, body := gunzipAll(t, res.Data)
	if bytes.Contains(body, []byte("CANARY7731user")) || bytes.Contains(res.Data, []byte("CANARY7731.tar")) {
		t.Fatal("canary survived in tar.gz")
	}
	if len(readTARBytes(t, body)) != 1 {
		t.Fatal("archive inside tar.gz changed")
	}
}

// TestGzipUnknownContentRefused checks a gzip stream whose content is of no
// known type is refused, not passed through.
func TestGzipUnknownContentRefused(t *testing.T) {
	in := gzipOf(t, gzip.Header{}, []byte("CANARY7731 plain text with no known signature"))
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown content: %v", err)
	}
}

// TestGzipBadCRCRefused checks a damaged trailer is refused.
func TestGzipBadCRCRefused(t *testing.T) {
	in := gzipOf(t, gzip.Header{}, []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"))
	in[len(in)-8] ^= 0xFF
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("bad CRC: %v", err)
	}
}

// TestGzipBombRefused checks a stream that inflates past the limit is refused.
func TestGzipBombRefused(t *testing.T) {
	in := gzipOf(t, gzip.Header{}, make([]byte, 2<<20))
	if _, err := Clean(context.Background(), in, Options{MaxDecompressedBytes: 1 << 20}); !errors.Is(err, ErrLimit) {
		t.Fatalf("bomb: %v", err)
	}
}

// TestGzipIdempotent checks Clean(Clean(x)) == Clean(x), and that the second
// report removes nothing.
func TestGzipIdempotent(t *testing.T) {
	in := gzipOf(t, gzip.Header{Name: "CANARY7731", Comment: "c"}, tinyPNGWithText(t, "CANARY7731png"))
	first := mustClean(t, in, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("second clean changed the output")
	}
	if len(second.Report.Removed) != 0 {
		t.Fatalf("second clean removed %+v", second.Report.Removed)
	}
}

// tinyTime is a fixed time used by the fuzz seeds.
func tinyTime() time.Time { return time.Unix(1700000000, 0) }
