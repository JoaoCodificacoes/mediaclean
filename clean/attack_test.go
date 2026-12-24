package clean

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The attack tests build hostile files in memory from public descriptions of known
// attacks and clean each one under the default limits. A file must be cleaned or
// refused with a typed error, within a time and a memory limit. docs/results/attacks.md
// has the measured numbers.

// attack is one generated file. build gets n, the size of the dimension under
// attack (entries, frames, nesting), so the cost can be measured as n grows.
type attack struct {
	name  string
	n     int
	build func(n int) []byte
	opts  Options
	// refuse, when set, is the error the file must be refused with.
	refuse error
}

// Limits for one attack. The time limit is far above what the files need, so a busy
// machine does not fail the test; the attacks they guard against took minutes or
// gigabytes.
const (
	attackMaxTime = 10 * time.Second
	attackMaxHeap = 700 << 20
)

// attackResult is what one run cost.
type attackResult struct {
	res   Result
	err   error
	took  time.Duration
	heap  uint64 // highest live heap seen, above the heap before the run
	total uint64 // bytes allocated in all
}

// runAttack cleans data and measures it. A goroutine samples the heap, because a
// peak that is freed again is what kills a server.
func runAttack(ctx context.Context, data []byte, opts Options) attackResult {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > peak.Load() {
				peak.Store(m.HeapAlloc)
			}
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	start := time.Now()
	res, err := Clean(ctx, data, opts)
	r := attackResult{res: res, err: err, took: time.Since(start)}
	close(stop)
	<-done
	runtime.ReadMemStats(&after)
	r.total = after.TotalAlloc - before.TotalAlloc
	if p := max(peak.Load(), after.HeapAlloc); p > before.HeapAlloc {
		r.heap = p - before.HeapAlloc
	}
	return r
}

// attacks is every generated attack, by class.
func attacks() []attack {
	var all []attack
	for _, group := range [][]attack{
		imageAttacks(), archiveAttacks(), mediaAttacks(), pdfAttacks(), markupAttacks(), officeAttacks(),
	} {
		all = append(all, group...)
	}
	return all
}

// TestAttacks checks the time and memory of each attack. The race detector makes the code
// about ten times slower, so CI runs this test in a step of its own without it.
func TestAttacks(t *testing.T) {
	if raceEnabled {
		t.Skip("the limits are for code without the race detector")
	}
	for _, a := range attacks() {
		t.Run(a.name, func(t *testing.T) {
			data := a.build(a.n)
			r := runAttack(context.Background(), data, a.opts)
			t.Logf("%d bytes in, %d out, %v, heap %d MiB, err %v", len(data), len(r.res.Data), r.took, r.heap>>20, r.err)
			if r.err != nil && !typedRefusal(r.err) {
				t.Errorf("untyped error: %v", r.err)
			}
			if a.refuse != nil && !errors.Is(r.err, a.refuse) {
				t.Errorf("got %v, want %v", r.err, a.refuse)
			}
			if r.took > attackMaxTime {
				t.Errorf("took %v, limit %v", r.took, attackMaxTime)
			}
			if r.heap > attackMaxHeap {
				t.Errorf("held %d MiB, limit %d MiB", r.heap>>20, attackMaxHeap>>20)
			}
		})
	}
}

// slowFiles are files of ordinary structure that are large enough to clean for a while,
// for the tests of cancellation. n is the size of the content in MiB.
func slowFiles() []attack {
	text := func(n int) string { return strings.Repeat("lorem ipsum 0123 (dolor) ", n<<20/25) }
	random := func(n int) []byte {
		b := make([]byte, n<<20)
		x := uint32(1)
		for i := range b {
			x = x*1664525 + 1013904223
			b[i] = byte(x >> 24)
		}
		return b
	}
	return []attack{
		{name: "slow-zip", n: 60, build: func(n int) []byte {
			return atkZIP(1, func(int) (string, []byte) { return "a.txt", []byte(text(n)) })
		}},
		{name: "slow-gzip", n: 60, build: func(n int) []byte { return atkGzip(atkSVG("", "<text>"+text(n)+"</text>")) }},
		{name: "slow-svg", n: 60, build: func(n int) []byte { return atkSVG("", "<text>"+text(n)+"</text>") }},
		{name: "slow-xml", n: 60, build: func(n int) []byte { return []byte("<a>" + text(n) + "</a>") }},
		{name: "slow-css", n: 30, build: func(n int) []byte {
			return []byte(strings.Repeat(".a{background:url(b.png);color:red}\n", n<<20/36))
		}},
		{name: "slow-docx", n: 60, build: func(n int) []byte {
			return atkDOCX("word/document.xml", atkDocHead+"<w:p><w:r><w:t>"+text(n)+"</w:t></w:r></w:p></w:body></w:document>")
		}},
		{name: "slow-pdf", n: 50, build: func(n int) []byte {
			return pdfMake(pdfPlan{content: strings.Repeat("BT (lorem) Tj ET\n", n<<20/17)})
		}},
		{name: "slow-jpeg", n: 100, build: func(n int) []byte {
			scan := random(n)
			for i, c := range scan {
				if c == 0xFF {
					scan[i] = 0
				}
			}
			b := atkJPEG(8, 8)
			return append(append(b[:len(b)-2:len(b)-2], scan...), 0xFF, 0xD9)
		}},
		{name: "slow-png", n: 100, build: func(n int) []byte { return atkPNG(8, 8, pngChunk("IDAT", random(n))) }},
		{name: "slow-mp3", n: 100, build: func(n int) []byte { return mp3ManyFrames(n << 20 / 417) }},
		{name: "slow-h264", n: 100, build: func(n int) []byte {
			sample := append(beU32(uint32(n<<20)), random(n)...)
			sample[4] = 0x41
			return atkMP4(sample, atkTrak(1, "avc1", testBox("stsc", beU32(0, 1, 1, 1, 1)),
				testBox("stsz", beU32(0, uint32(len(sample)), 1)), testBox("stco", beU32(0, 1, atkMdat))))
		}},
		{name: "slow-ogg", n: 100, build: func(n int) []byte {
			pk := oggCodecStreams("c")["opus"]
			for range n * 16 {
				pk = append(pk, make([]byte, 65000))
			}
			return oggStream(1, pk, make([]uint64, len(pk)))
		}},
		{name: "slow-flac", n: 100, build: func(n int) []byte {
			f := flacTestFrame(0, 64, 2, 16, 100, true)
			return flacTestFile(bytes.Repeat(f, min(90000, n<<20/len(f))))
		}},
	}
}

// TestCancelStops checks that Clean returns soon after its context is done, also in the
// long loops over one large part.
func TestCancelStops(t *testing.T) {
	for _, a := range slowFiles() {
		t.Run(a.name, func(t *testing.T) {
			data := a.build(a.n / 5)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, err := Clean(ctx, data, a.opts)
			took := time.Since(start) - 10*time.Millisecond
			t.Logf("%d bytes, returned %v after the deadline, err %v", len(data), took, err)
			if err == nil {
				t.Skip("cleaned before the deadline")
			}
			if took > time.Second {
				t.Errorf("returned %v after the deadline", took)
			}
		})
	}
}

// TestFieldSweep writes extreme numbers over each place of a small file of each format, one
// at a time, and checks that none of them stops the cleaner or makes it slow. The test
// takes a sample of 400 changes for each file, or as many as SWEEP says. SWEEP_DIR names a
// folder with more files to use.
func TestFieldSweep(t *testing.T) {
	files := atkHosts()
	files["cr2"], _ = cr2Generate()
	files["cr3"] = cr3Generate()
	files["arw"], _ = arwGenerate("ILCE-7M3")
	files["asf"], _ = asfTestFile()
	files["fragmented mp4"] = atkFragmented(2, atkMdat, 64)
	files["aiff"] = aiffManyChunks(1)
	files["heif grid"] = richHEIF().bytes()
	if dir := os.Getenv("SWEEP_DIR"); dir != "" {
		files = map[string][]byte{}
		names, _ := os.ReadDir(dir)
		for _, n := range names {
			files[n.Name()], _ = os.ReadFile(dir + "/" + n.Name())
		}
	}
	values := [][]byte{{0, 0, 0, 0}, {0xFF, 0xFF, 0xFF, 0xFF}, {0x7F, 0xFF, 0xFF, 0xFF}, {0xFF, 0xFF, 0xFF, 0x7F}, {0, 0, 0, 1}, {0xFF, 0xFF}, {0}}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			most := 400
			if n, err := strconv.Atoi(os.Getenv("SWEEP")); err == nil {
				most = n
			}
			step := (len(data)*len(values) + most - 1) / most
			var slowest time.Duration
			at, runs, cleaned := 0, 0, 0
			for i := 0; i < len(data)*len(values); i += step {
				place, v := i/len(values), values[i%len(values)]
				bad := bytes.Clone(data)
				copy(bad[place:], v)
				start := time.Now()
				_, err := Clean(context.Background(), bad, Options{})
				if took := time.Since(start); took > slowest {
					slowest, at = took, i
				}
				if err != nil && !typedRefusal(err) {
					t.Fatalf("byte %d set to %x: %v", place, v, err)
				}
				runs++
				if err == nil {
					cleaned++
				}
			}
			t.Logf("%d bytes, %d files, %d cleaned, slowest %v (byte %d set to %x)", len(data), runs, cleaned, slowest, at/len(values), values[at%len(values)])
			if slowest > 2*time.Second {
				t.Errorf("one file took %v", slowest)
			}
		})
	}
}

// TestAttackOne measures one attack at a chosen size, for the tables in the result
// file: ATTACK=name:n go test ./clean -run TestAttackOne -v
// A third number cancels the context after that many milliseconds. With ATTACK_OUT the file
// is written there and not cleaned.
func TestAttackOne(t *testing.T) {
	parts := strings.Split(os.Getenv("ATTACK")+"::", ":")
	name := parts[0]
	if name == "" {
		t.Skip("ATTACK is not set")
	}
	for _, a := range append(attacks(), slowFiles()...) {
		if a.name != name {
			continue
		}
		n := a.n
		if parts[1] != "" {
			n, _ = strconv.Atoi(parts[1])
		}
		data := a.build(n)
		if out := os.Getenv("ATTACK_OUT"); out != "" {
			if err := os.WriteFile(out, data, 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
		ctx := context.Background()
		if after, err := strconv.Atoi(parts[2]); err == nil {
			c, cancel := context.WithTimeout(ctx, time.Duration(after)*time.Millisecond)
			defer cancel()
			ctx = c
		}
		r := runAttack(ctx, data, a.opts)
		fmt.Printf("ATTACK %s n=%d in=%d out=%d ms=%d heapMB=%d totalMB=%d err=%v\n",
			name, n, len(data), len(r.res.Data), r.took.Milliseconds(), r.heap>>20, r.total>>20, r.err)
		return
	}
	t.Fatalf("no attack %q", name)
}

// TestLimitsLeaveRoomForRealFiles holds the limits that grow with the file against the
// real files that came closest to them: each may use at most half of what it is allowed.
func TestLimitsLeaveRoomForRealFiles(t *testing.T) {
	// An EPUB of 1075477 bytes, full of formulas, reads 3390771 XML nodes in its passes.
	j := newJob(context.Background(), Options{}.withDefaults(), FormatEPUB)
	j.shared.input = 1075477
	*j.shared.nodes = 4 * 2 * 3390771
	if err := j.checkNodes(); err != nil {
		t.Errorf("XML nodes: %v", err)
	}
	// A PDF of 2215244 bytes has 112903 values.
	j = newJob(context.Background(), Options{}.withDefaults(), FormatPDF)
	j.shared.input = 2215244
	j.shared.values = 2 * 112903
	if err := j.countValue(); err != nil {
		t.Errorf("PDF values: %v", err)
	}
}
