package clean

import (
	"bytes"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoaoCodificacoes/mediaclean/internal/hostfn"
)

var updateScanGolden = flag.Bool("update", false, "rewrite clean/testdata/scan_ff_vectors.txt")

const scanGoldenPath = "testdata/scan_ff_vectors.txt"

// scanVectors returns the test inputs: adversarial cases first, then pseudo-random
// buffers from a fixed linear congruential generator. The Java test generates the
// same bytes from the golden file, so the two sides test identical data.
func scanVectors() []struct {
	data  []byte
	start int
} {
	var out []struct {
		data  []byte
		start int
	}
	add := func(data []byte, start int) {
		out = append(out, struct {
			data  []byte
			start int
		}{data, start})
	}
	ff := byte(0xFF)
	add(nil, 0)
	add([]byte{}, 0)
	add([]byte{ff}, 0)
	add([]byte{ff, 0x00}, 0)
	add([]byte{ff, 0xD0}, 0)
	add([]byte{ff, 0xD7}, 0)
	add([]byte{ff, ff}, 0)
	add([]byte{ff, ff, 0xD9}, 0)
	add([]byte{ff, ff, ff, 0x00, ff, 0xD0, ff, 0xDA}, 0)
	add([]byte{0x00, ff, 0x00, ff, 0xD9}, 1)
	add(bytes.Repeat([]byte{ff}, 300), 0)
	add(append(bytes.Repeat([]byte{ff}, 300), 0x00), 0)
	add(append(bytes.Repeat([]byte{ff, 0x00}, 100), ff, 0xD9), 0)
	add(append(bytes.Repeat([]byte{ff, 0xD3}, 40), 0x12), 2)
	add([]byte{0x12, 0x34, ff}, 3)
	add([]byte{0x12, 0x34, ff}, 2)
	add([]byte{ff, 0xD9}, 2)
	state := uint64(0x9E3779B97F4A7C15)
	next := func() uint64 {
		state = state*6364136223846793005 + 1442695040888963407
		return state >> 33
	}
	for v := 0; v < 2000; v++ {
		n := int(next() % 260)
		density := next() % 100
		data := make([]byte, n)
		for i := range data {
			r := next() % 100
			switch {
			case r < density:
				data[i] = 0xFF
			case r < density+10:
				data[i] = 0x00
			case r < density+15:
				data[i] = byte(0xD0 + next()%8)
			default:
				data[i] = byte(next())
			}
		}
		start := 0
		if n > 0 {
			start = int(next() % uint64(n+1))
		}
		add(data, start)
	}
	return out
}

// scanSpec is the reference answer: the first offset at or after start that is
// 0xFF followed by a byte other than 0x00, 0xFF and a restart marker, or len(data).
func scanSpec(data []byte, start int) int {
	for k := start; k < len(data); k++ {
		if isScanCandidate(data, k) {
			return k
		}
	}
	return len(data)
}

func goldenText() string {
	var b strings.Builder
	for _, v := range scanVectors() {
		fmt.Fprintf(&b, "%s %d %d\n", hex.EncodeToString(v.data), v.start, scanSpec(v.data, v.start))
	}
	return b.String()
}

func TestScanGoldenVectors(t *testing.T) {
	path := filepath.FromSlash(scanGoldenPath)
	want := goldenText()
	if *updateScanGolden {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run go test -run TestScanGoldenVectors -update ./clean", err)
	}
	if string(got) != want {
		t.Fatalf("%s is stale; run go test -run TestScanGoldenVectors -update ./clean", path)
	}
}

// withHost installs f as the host scan for the duration of the test.
func withHost(t *testing.T, f func(p []byte) int) {
	t.Helper()
	hostfn.ScanFF = f
	t.Cleanup(func() { hostfn.ScanFF = nil })
}

// TestScanMatchesSpecWithAndWithoutHost checks the Go search and a correct host
// against the spec, and a host that lies (random, out of range, or pointing at a
// byte that is not a candidate) must not change the answer.
func TestScanMatchesSpecWithAndWithoutHost(t *testing.T) {
	lies := map[string]func(p []byte) int{
		"out of range": func(p []byte) int { return len(p) + 1 },
		"negative":     func(p []byte) int { return -1 },
		"always zero":  func(p []byte) int { return 0 },
		"last byte":    func(p []byte) int { return len(p) - 1 },
		"huge":         func(p []byte) int { return 1 << 30 },
	}
	correct := func(p []byte) int { return scanSpec(p, 0) }
	for _, v := range scanVectors() {
		check := func(name string) {
			got := scanEndForTest(v.data, v.start)
			if got != scanSpecEnd(v.data, v.start) {
				t.Fatalf("%s: data %x start %d: got %d, want %d", name, v.data, v.start, got, scanSpecEnd(v.data, v.start))
			}
		}
		check("go")
		withHost(t, correct)
		check("correct host")
		for name, f := range lies {
			withHost(t, f)
			check(name)
		}
		hostfn.ScanFF = nil
	}
}

// scanEndForTest runs the production scan loop.
func scanEndForTest(data []byte, start int) int {
	return jpegScanEnd(data, start)
}

// scanSpecEnd is the end of the entropy-coded data: the spec candidate, after
// skipping stuffed zero bytes, restart markers and 0xFF 0xFF pairs as the scan does.
func scanSpecEnd(data []byte, start int) int {
	i := start
	for i < len(data) {
		k := scanSpec(data, i)
		if k+1 >= len(data) {
			return len(data)
		}
		switch n := data[k+1]; {
		case n == 0x00, n >= 0xD0 && n <= 0xD7:
			i = k + 2
		case n == 0xFF:
			i = k + 1
		default:
			return k
		}
	}
	return len(data)
}
