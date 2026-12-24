package clean

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
)

// This file finds the objects of a PDF file. The newest cross-reference
// section is read first and older ones (the /Prev chain) only fill in numbers
// it does not define, so every object has the definition of its newest
// revision. Hybrid files (/XRefStm) and object streams are read. When the
// chain is broken, every "N G obj" in the file is scanned and the last
// occurrence of each number is used.

// pdfEntry is one cross-reference entry.
type pdfEntry struct {
	kind int // 0 free, 1 at an offset, 2 inside object stream
	off  int // offset for kind 1, object stream number for kind 2
	idx  int // index inside the object stream for kind 2
}

// pdfFile is a parsed PDF file: its objects are loaded on demand.
type pdfFile struct {
	j       *job
	b       []byte
	entries map[int]pdfEntry
	scan    map[int]int // offsets of "N G obj" found by scanning, last one wins
	cache   map[int]pdfObj
	missing map[int]bool
	busy    map[int]bool
	stm     map[int]map[int]pdfObj // loaded object streams: stream number -> objects
	root    int                    // object number of the catalogue, 0 if none
	id      pdfObj                 // the /ID of the newest trailer, nil if none
	// sections is the number of cross-reference sections read, a count of revisions.
	sections int
	encrypt  bool
	version  string
	// infoRef is the /Info entry of the newest trailer that has one.
	infoRef pdfObj
}

// info returns the document information dictionary, or nil.
func (f *pdfFile) info() pdfObj {
	if r, ok := f.infoRef.(pdfRef); ok {
		return f.resolve(r.num)
	}
	return nil
}

// pdfObjHeaders calls found for every "N G obj" header in b, in file order, with
// the bounds of N. It is written by hand because regexp pulls in Unicode tables
// whose initialiser is too large for a Java method, which breaks the Java build.
func pdfObjHeaders(b []byte, found func(start, end int)) {
	back := func(i int, in func(byte) bool) int {
		for i > 0 && in(b[i-1]) {
			i--
		}
		return i
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for pos := 0; ; {
		k := bytes.Index(b[pos:], []byte("obj"))
		if k < 0 {
			return
		}
		obj := pos + k
		pos = obj + 3
		genEnd := back(obj, pdfWhite)
		gen := back(genEnd, digit)
		end := back(gen, pdfWhite)
		start := back(end, digit)
		if genEnd < obj && gen < genEnd && genEnd-gen <= 5 && end < gen && start < end && end-start <= 10 {
			found(start, end)
		}
	}
}

// openPDF parses the file structure. It returns an error only when no
// catalogue can be found at all.
func openPDF(j *job, b []byte) (*pdfFile, error) {
	f := &pdfFile{
		j:       j,
		b:       b,
		entries: map[int]pdfEntry{},
		cache:   map[int]pdfObj{},
		missing: map[int]bool{},
		busy:    map[int]bool{},
		stm:     map[int]map[int]pdfObj{},
	}
	f.version = pdfVersion(b)
	if ok := f.readChain(); !ok || f.root == 0 {
		// A broken chain: start over from the object scan.
		f.entries = map[int]pdfEntry{}
		f.cache = map[int]pdfObj{}
		f.missing = map[int]bool{}
		f.stm = map[int]map[int]pdfObj{}
		f.sections = 0
		f.id = nil
		f.infoRef = nil
		f.encrypt = false
		f.root = 0
	}
	f.scanAll()
	if f.root == 0 {
		f.findRootByScan()
	}
	if f.root == 0 {
		return nil, fmt.Errorf("%w: no document catalogue", ErrMalformed)
	}
	if f.encrypt {
		return nil, fmt.Errorf("%w: file is encrypted; this version cannot clean encrypted PDFs", ErrEncrypted)
	}
	return f, nil
}

// pdfVersion returns the version after %PDF- (for example "1.7"), or "1.4".
func pdfVersion(b []byte) string {
	i := bytes.Index(b, []byte("%PDF-"))
	if i < 0 || i+8 > len(b) {
		return "1.4"
	}
	v := b[i+5 : i+8]
	if v[0] >= '1' && v[0] <= '2' && v[1] == '.' && v[2] >= '0' && v[2] <= '9' {
		return string(v)
	}
	return "1.4"
}

// readChain follows the cross-reference sections from the last startxref.
// It returns false when the chain cannot be read.
func (f *pdfFile) readChain() bool {
	i := bytes.LastIndex(f.b, []byte("startxref"))
	if i < 0 {
		return false
	}
	lx := &pdfLexer{b: f.b, p: i + len("startxref")}
	v, err := lx.value(0, 1, func() error { return nil })
	n, ok := v.(pdfInt)
	off := pdfClamp(int64(n))
	if err != nil || !ok || off < 0 || off >= len(f.b) {
		return false
	}
	seen := map[int]bool{}
	for {
		if seen[off] {
			return true
		}
		seen[off] = true
		if err := f.j.tick(); err != nil {
			return false
		}
		trailer, err := f.readSection(off)
		if err != nil {
			return f.root != 0
		}
		f.sections++
		if f.id == nil {
			if v, ok := trailer.get("ID"); ok {
				f.id = v
			}
		}
		if f.infoRef == nil {
			if v, ok := trailer.get("Info"); ok {
				f.infoRef = v
			}
		}
		if _, ok := trailer.get("Encrypt"); ok {
			f.encrypt = true
		}
		if f.root == 0 {
			if r, ok := trailer.get("Root"); ok {
				if ref, ok := r.(pdfRef); ok {
					f.root = ref.num
				}
			}
		}
		prev, ok := trailer.int("Prev")
		if !ok {
			return f.root != 0
		}
		off = pdfClamp(prev)
		if off < 0 || off >= len(f.b) {
			return f.root != 0
		}
	}
}

// readSection reads one classic or stream cross-reference section at off,
// records its entries (newest wins) and returns its trailer dictionary.
func (f *pdfFile) readSection(off int) (*pdfDict, error) {
	lx := &pdfLexer{b: f.b, p: off}
	lx.skip()
	if bytes.HasPrefix(f.b[lx.p:], []byte("xref")) {
		lx.p += 4
		return f.readTable(lx)
	}
	// A cross-reference stream: an indirect object whose dictionary is /Type /XRef.
	_, obj, err := f.parseIndirect(off, -1)
	if err != nil {
		return nil, err
	}
	st, ok := obj.(*pdfStream)
	if !ok || st.dict.name("Type") != "XRef" {
		return nil, fmt.Errorf("%w: no cross-reference section at offset", ErrMalformed)
	}
	f.readXRefStream(st)
	return st.dict, nil
}

// readTable reads the entries after the xref keyword and the trailer dictionary.
func (f *pdfFile) readTable(lx *pdfLexer) (*pdfDict, error) {
	// Table fields are not charged to the entry budget: each entry uses at
	// least a few input bytes, so the table size is bounded by the file size.
	tick := pdfNoTick
	tickEntry := f.j.tick
	// The table's entries are merged after the trailer is read: in a hybrid
	// file the table marks compressed objects free and XRefStm places them.
	table := map[int]pdfEntry{}
	for {
		lx.skip()
		if bytes.HasPrefix(lx.b[lx.p:], []byte("trailer")) {
			break
		}
		start, err := lx.value(0, 1, tick)
		if err != nil {
			return nil, err
		}
		count, err := lx.value(0, 1, tick)
		if err != nil {
			return nil, err
		}
		s, ok1 := start.(pdfInt)
		c, ok2 := count.(pdfInt)
		if !ok1 || !ok2 || s < 0 || s > maxPDFObject || c < 0 || c > 1<<24 {
			return nil, errPDFSyntax
		}
		for k := int64(0); k < int64(c); k++ {
			if err := tickEntry(); err != nil {
				return nil, err
			}
			ov, err := lx.value(0, 1, tick)
			if err != nil {
				return nil, err
			}
			gv, err := lx.value(0, 1, tick)
			if err != nil {
				return nil, err
			}
			lx.skip()
			tv := lx.regular()
			o, ok1 := ov.(pdfInt)
			_, ok2 := gv.(pdfInt)
			if !ok1 || !ok2 || (string(tv) != "n" && string(tv) != "f") {
				return nil, errPDFSyntax
			}
			num := pdfClamp(int64(s) + k)
			if string(tv) == "n" && o > 0 {
				table[num] = pdfEntry{kind: 1, off: pdfClamp(int64(o))}
			} else {
				table[num] = pdfEntry{kind: 0}
			}
		}
	}
	lx.p += len("trailer")
	v, err := lx.value(0, maxPDFDepth, tick)
	if err != nil {
		return nil, err
	}
	d := dictOf(v)
	if d == nil {
		return nil, errPDFSyntax
	}
	// Hybrid file: the compressed part of this revision is in an XRefStm stream.
	if xo, ok := d.int("XRefStm"); ok && xo > 0 && pdfClamp(xo) < len(f.b) {
		if _, obj, err := f.parseIndirect(pdfClamp(xo), -1); err == nil {
			if st, ok := obj.(*pdfStream); ok {
				f.readXRefStream(st)
			}
		}
	}
	for num, e := range table {
		if _, done := f.entries[num]; !done {
			f.entries[num] = e
		}
	}
	return d, nil
}

// maxPDFDepth bounds nesting of arrays and dictionaries.
const maxPDFDepth = 64

// pdfNoTick is passed to the lexer for the numbers around objects. They are not
// charged to the entry budget: they use input bytes, and the budget counts objects,
// which the callers charge once each.
func pdfNoTick() error { return nil }

// pdfFreeValues is the number of values a PDF may hold whatever its size.
const pdfFreeValues = 1 << 20

// countValue is passed to the lexer inside an object. A value takes up to a hundred
// bytes of memory but can be one byte of an object stream that is itself packed a
// thousand times, so the number allowed grows with the file as it is stored.
func (j *job) countValue() error {
	j.shared.values++
	if limit := pdfFreeValues + j.shared.input/2; j.shared.values > limit {
		return j.shared.reach(fmt.Errorf("%w: PDF has more than %d values", ErrLimit, limit))
	}
	if j.shared.values&4095 == 0 {
		return j.ctx.Err()
	}
	return nil
}

// readXRefStream records the entries of a cross-reference stream. Entries
// already defined by a newer section (or by the table of a hybrid file)
// are not replaced.
func (f *pdfFile) readXRefStream(st *pdfStream) {
	wv, _ := st.dict.get("W")
	wa, ok := wv.(pdfArray)
	if !ok || len(wa) != 3 {
		return
	}
	var w [3]int
	for i := range wa {
		n, ok := wa[i].(pdfInt)
		if !ok || n < 0 || n > 8 {
			return
		}
		w[i] = int(n)
	}
	rowLen := w[0] + w[1] + w[2]
	if rowLen == 0 {
		return
	}
	data, err := pdfDecodeStream(f.j, st.dict, st.raw)
	if err != nil {
		return
	}
	size, _ := st.dict.int("Size")
	index := []int64{0, size}
	if iv, ok := st.dict.get("Index"); ok {
		if ia, ok := iv.(pdfArray); ok {
			index = index[:0]
			for _, e := range ia {
				if n, ok := e.(pdfInt); ok {
					index = append(index, int64(n))
				}
			}
		}
	}
	pos := 0
	for k := 0; k+1 < len(index); k += 2 {
		start, count := index[k], index[k+1]
		if start < 0 || start > maxPDFObject || count < 0 || count > 1<<24 {
			return
		}
		for i := int64(0); i < count; i++ {
			if pos+rowLen > len(data) {
				return
			}
			if err := f.j.tick(); err != nil {
				return
			}
			typ := 1
			if w[0] > 0 {
				typ = readBE(data[pos : pos+w[0]])
			}
			f2 := readBE(data[pos+w[0] : pos+w[0]+w[1]])
			g := readBE(data[pos+w[0]+w[1] : pos+rowLen])
			pos += rowLen
			num := pdfClamp(start + i)
			if _, done := f.entries[num]; done {
				continue
			}
			switch typ {
			case 0:
				f.entries[num] = pdfEntry{kind: 0}
			case 1:
				f.entries[num] = pdfEntry{kind: 1, off: f2}
			case 2:
				f.entries[num] = pdfEntry{kind: 2, off: f2, idx: g}
			}
		}
	}
}

// maxPDFObject is above the highest object number the format allows (8388607).
const maxPDFObject = 1 << 30

// pdfClamp converts a number from the file to an int that is safe to compare and
// add: a negative number becomes -1, and one past any offset in a file becomes the
// largest 32-bit integer. Without it, adding a hostile length to an offset wraps
// around and passes the bounds check.
func pdfClamp(n int64) int {
	if n < 0 {
		return -1
	}
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(n)
}

// readBE reads a big-endian integer of up to 8 bytes, with the upper bound of
// pdfClamp.
func readBE(b []byte) int {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(v)
}

// scanAll finds every "N G obj" header in the file. The last header for a
// number is the newest copy of it.
func (f *pdfFile) scanAll() {
	if f.scan != nil {
		return
	}
	f.scan = map[int]int{}
	pdfObjHeaders(f.b, func(start, end int) {
		n, err := strconv.Atoi(string(f.b[start:end]))
		if err == nil && n > 0 {
			f.scan[n] = start
		}
	})
}

// findRootByScan looks for the catalogue when no trailer gave one: the last
// object whose dictionary has /Type /Catalog.
func (f *pdfFile) findRootByScan() {
	best := 0
	for num, off := range f.scan {
		if err := f.j.tick(); err != nil {
			return
		}
		_, obj, err := f.parseIndirect(off, num)
		if err != nil {
			continue
		}
		if d := dictOf(obj); d != nil && d.name("Type") == "Catalog" && num > best {
			best = num
		}
	}
	f.root = best
	if best != 0 {
		delete(f.cache, best)
	}
}

// parseIndirect parses the indirect object whose header starts at off. When
// want is not -1 the header number must equal it.
func (f *pdfFile) parseIndirect(off, want int) (int, pdfObj, error) {
	if off < 0 || off >= len(f.b) {
		return 0, nil, errPDFSyntax
	}
	lx := &pdfLexer{b: f.b, p: off}
	if err := f.j.tick(); err != nil {
		return 0, nil, err
	}
	num, obj, err := f.parseObject(lx, want)
	// A string or comment that never ends runs to the end of the file, and a file can
	// start one in each of its objects.
	if err := f.j.reuse(int64(lx.p - off)); err != nil {
		return 0, nil, err
	}
	return num, obj, err
}

// parseObject parses the object for parseIndirect, from the position of lx.
func (f *pdfFile) parseObject(lx *pdfLexer, want int) (int, pdfObj, error) {
	nv, err := lx.value(0, 1, pdfNoTick)
	if err != nil {
		return 0, nil, err
	}
	n, ok := nv.(pdfInt)
	if !ok || n <= 0 {
		return 0, nil, errPDFSyntax
	}
	if want >= 0 && pdfClamp(int64(n)) != want {
		return 0, nil, errPDFSyntax
	}
	if _, err := lx.value(0, 1, pdfNoTick); err != nil {
		return 0, nil, err
	}
	lx.skip()
	if string(lx.regular()) != "obj" {
		return 0, nil, errPDFSyntax
	}
	v, err := lx.value(0, maxPDFDepth, f.j.countValue)
	if err != nil {
		return 0, nil, err
	}
	d, isDict := v.(*pdfDict)
	if !isDict {
		return pdfClamp(int64(n)), v, nil
	}
	// A stream: the keyword follows the dictionary.
	if string(lx.peekKeyword()) != "stream" {
		return pdfClamp(int64(n)), d, nil
	}
	lx.skip()
	lx.p += len("stream")
	if lx.p < len(f.b) && f.b[lx.p] == '\r' {
		lx.p++
	}
	if lx.p < len(f.b) && f.b[lx.p] == '\n' {
		lx.p++
	}
	raw, err := f.streamBytes(d, lx.p)
	if err != nil {
		return 0, nil, err
	}
	return pdfClamp(int64(n)), &pdfStream{dict: d, raw: raw}, nil
}

// streamBytes returns the data of a stream starting at start. Length is
// used when it is right (followed by endstream); otherwise the data ends at
// the next endstream keyword, without its end-of-line bytes.
func (f *pdfFile) streamBytes(d *pdfDict, start int) ([]byte, error) {
	if start > len(f.b) {
		return nil, errPDFSyntax
	}
	length := -1
	if lv, ok := d.get("Length"); ok {
		switch l := lv.(type) {
		case pdfInt:
			length = pdfClamp(int64(l))
		case pdfRef:
			if t, ok := f.resolve(l.num).(pdfInt); ok {
				length = pdfClamp(int64(t))
			}
		}
	}
	if length >= 0 && length <= len(f.b)-start {
		rest := f.b[start+length:]
		k := 0
		for k < len(rest) && pdfWhite(rest[k]) && k < 4 {
			k++
		}
		if bytes.HasPrefix(rest[k:], []byte("endstream")) {
			return f.b[start : start+length], nil
		}
	}
	end := bytes.Index(f.b[start:], []byte("endstream"))
	searched := end
	if end < 0 {
		searched = len(f.b) - start
	}
	if err := f.j.reuse(int64(searched)); err != nil {
		return nil, err
	}
	if end < 0 {
		return nil, fmt.Errorf("%w: stream without endstream", ErrMalformed)
	}
	data := f.b[start : start+end]
	switch {
	case bytes.HasSuffix(data, []byte("\r\n")):
		data = data[:len(data)-2]
	case bytes.HasSuffix(data, []byte("\n")), bytes.HasSuffix(data, []byte("\r")):
		data = data[:len(data)-1]
	}
	return data, nil
}

// resolve returns the object with number num, or nil when it does not exist
// or is free. A damaged cross-reference entry falls back to the scan.
func (f *pdfFile) resolve(num int) pdfObj {
	if v, ok := f.cache[num]; ok {
		return v
	}
	if f.missing[num] || f.busy[num] {
		return nil
	}
	f.busy[num] = true
	defer delete(f.busy, num)
	var obj pdfObj
	e, listed := f.entries[num]
	if listed && e.kind == 0 {
		f.missing[num] = true
		return nil
	}
	if listed {
		obj = f.loadEntry(num, e)
	}
	if obj == nil {
		if off, ok := f.scan[num]; ok {
			if _, o, err := f.parseIndirect(off, num); err == nil {
				obj = o
			}
		}
	}
	if obj == nil {
		f.missing[num] = true
		return nil
	}
	f.cache[num] = obj
	return obj
}

// loadEntry loads an object from its cross-reference entry. It returns nil on
// any damage, so the caller can try the scan.
func (f *pdfFile) loadEntry(num int, e pdfEntry) pdfObj {
	switch e.kind {
	case 1:
		if e.off <= 0 || e.off >= len(f.b) {
			return nil
		}
		_, o, err := f.parseIndirect(e.off, num)
		if err != nil {
			return nil
		}
		return o
	case 2:
		objs := f.loadObjStm(e.off)
		if objs == nil {
			return nil
		}
		return objs[num]
	}
	return nil
}

// loadObjStm decodes object stream stm and returns its objects by number.
func (f *pdfFile) loadObjStm(stm int) map[int]pdfObj {
	if objs, ok := f.stm[stm]; ok {
		return objs
	}
	f.stm[stm] = nil
	so := f.resolve(stm)
	st, ok := so.(*pdfStream)
	if !ok || st.dict.name("Type") != "ObjStm" {
		return nil
	}
	data, err := pdfDecodeStream(f.j, st.dict, st.raw)
	if err != nil {
		return nil
	}
	n, _ := st.dict.int("N")
	first, _ := st.dict.int("First")
	if n < 0 || n > 1<<20 || first < 0 || first > int64(len(data)) {
		return nil
	}
	head := &pdfLexer{b: data}
	nums := make([]int, 0, n)
	offs := make([]int, 0, n)
	for i := int64(0); i < n; i++ {
		if err := f.j.tick(); err != nil {
			break
		}
		a, err1 := head.value(0, 1, pdfNoTick)
		b, err2 := head.value(0, 1, pdfNoTick)
		ai, ok1 := a.(pdfInt)
		bi, ok2 := b.(pdfInt)
		if err1 != nil || err2 != nil || !ok1 || !ok2 {
			break
		}
		nums = append(nums, pdfClamp(int64(ai)))
		offs = append(offs, pdfClamp(int64(bi)))
	}
	objs := map[int]pdfObj{}
	for i := range nums {
		start := pdfClamp(first) + offs[i]
		if start < 0 || start > len(data) {
			continue
		}
		lx := &pdfLexer{b: data, p: start}
		if err := f.j.tick(); err != nil {
			break
		}
		v, err := lx.value(0, maxPDFDepth, f.j.countValue)
		// The header can give many members the same offset.
		if f.j.reuse(int64(lx.p-start)) != nil {
			break
		}
		if err != nil {
			continue
		}
		objs[nums[i]] = v
	}
	f.stm[stm] = objs
	return objs
}

// doc returns the catalogue object.
func (f *pdfFile) doc() *pdfDict {
	return dictOf(f.resolve(f.root))
}
