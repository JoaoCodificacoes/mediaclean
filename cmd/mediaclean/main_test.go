package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// pngWithText returns a small PNG with a tEXt author chunk written by hand.
func pngWithText(t *testing.T, author string) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	iend := bytes.LastIndex(data, []byte("IEND")) - 4
	chunk := []byte("tEXt" + "Author\x00" + author)
	out := append([]byte(nil), data[:iend]...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(chunk)-4))
	out = append(out, chunk...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(chunk))
	return append(out, data[iend:]...)
}

func TestCLIWritesCleanedNextToInput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(in, pngWithText(t, "JANE-AUTHOR"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{in}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	cleaned := filepath.Join(dir, "photo.cleaned.png")
	got, err := os.ReadFile(cleaned)
	if err != nil {
		t.Fatalf("no output written: %v", err)
	}
	if bytes.Contains(got, []byte("JANE-AUTHOR")) {
		t.Fatal("author text survived in the output file")
	}
	orig, _ := os.ReadFile(in)
	if !bytes.Contains(orig, []byte("JANE-AUTHOR")) {
		t.Fatal("the input file was changed")
	}
}

func TestCLINeverOverwritesAnOutput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(in, pngWithText(t, "x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "photo.cleaned.png"), []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{in}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1 when the output exists", code)
	}
	kept, _ := os.ReadFile(filepath.Join(dir, "photo.cleaned.png"))
	if string(kept) != "keep me" {
		t.Fatal("an existing output was overwritten")
	}
}

func TestCLIRefusesUnknownFileWithExitTwo(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(in, []byte("plain text, no known signature"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{in}, &out, &errb); code != 2 {
		t.Fatalf("exit %d, want 2 for a refusal", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.cleaned.txt")); err == nil {
		t.Fatal("an output was written for a refused file")
	}
}

func TestCLIUsageWithoutFiles(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
}

func TestCLIJSONIsOneDocumentOnStdout(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(in, pngWithText(t, "x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-json", in}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	var doc struct {
		File   string `json:"file"`
		Report struct {
			Format string `json:"Format"`
		} `json:"report"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v", err)
	}
	if doc.Report.Format != "PNG" {
		t.Fatalf("format = %q, want PNG", doc.Report.Format)
	}
}

func TestCLIInspectWritesNothing(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(in, pngWithText(t, "x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-inspect", in}, &out, &errb); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "photo.cleaned.png")); err == nil {
		t.Fatal("-inspect wrote an output file")
	}
}

// TestCLINameForDoubleExtension checks the cleaned name of a compressed file keeps
// its inner extension last: a.tar.gz becomes a.cleaned.tar.gz, not a.tar.cleaned.gz.
func TestCLINameForDoubleExtension(t *testing.T) {
	cases := map[string]string{
		"a.tar.gz":       "a.cleaned.tar.gz",
		"b.svg.gz":       "b.cleaned.svg.gz",
		"c.gz":           "c.cleaned.gz",
		"d.tgz":          "d.cleaned.tgz",
		"dir.x/e.png.gz": "dir.x/e.cleaned.png.gz",
	}
	for in, want := range cases {
		if got := cleanedName(in); got != want {
			t.Errorf("cleanedName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOutputKeepsInputPermissions(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "a.css")
	if err := os.WriteFile(in, []byte("a{color:red}"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst, err := writeCleaned(in, []byte("a{color:red}"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v; want 0600", st.Mode(), err)
	}
	if _, err := readLimited(dir); err == nil {
		t.Fatal("a directory was read")
	}
}
