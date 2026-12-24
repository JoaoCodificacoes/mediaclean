package clean

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/xml"
	"fmt"
	"io"
)

// job carries one Clean call: its options, its context and the findings made
// so far. A job is used by one goroutine only and is discarded after the call.
type job struct {
	// localRef, when set, reports whether a reference value names a member of
	// the package the file is in. The EPUB cleaner sets it for the SVG content
	// it cleans, so a picture the book holds is not cut out of its SVG.
	localRef func(v string) bool
	ctx      context.Context
	opts     Options
	format   Format
	removed  []Finding
	kept     []Finding
	// ridx and kidx index removed and kept by kind and location, so a merge is
	// a map lookup. A linear search made an archive of many unknown members
	// quadratic.
	ridx  map[findKey]int
	kidx  map[findKey]int
	ticks int
	// depth is the nesting level: 0 for the file itself, 1 for a member of an
	// archive, and so on. It is checked against Options.MaxDepth.
	depth int
	// shared is the state every job of one Clean call uses: the decompressed
	// bytes so far, which MaxDecompressedBytes limits for the whole call.
	shared *jobShared
	// pdfImage is set for a JPEG embedded in a PDF. Viewers ignore its EXIF
	// orientation, so the orientation is removed rather than rebuilt.
	pdfImage bool
}

// jobShared is the state shared by a top-level job and the jobs it starts for
// embedded files.
type jobShared struct {
	// input is the size of the file Clean was given.
	input        int64
	decompressed int64
	// reused is the bytes charged by reuse.
	reused int64
	// values is the PDF values charged by countValue.
	values int64
	// nodes is four times the XML nodes charged by countNode. It is a pointer so that the passes
	// of a trial are charged to the call too.
	nodes *int64
	// limit is the first limit the call reached. Some callers take an error in a part
	// they can do without for a reason to drop it; limit makes sure that a file cannot
	// use that to go on past its limits part after part.
	limit error
	// probe counts what the format detection decompresses. It is apart from
	// decompressed, because the same bytes are decompressed again to be cleaned.
	probe *jobShared
	// inflater and deflaters are reused for the members of archives. A new one takes
	// tens or hundreds of kilobytes, which is most of the time an archive of many small
	// members needs. Neither is in use while a member is being cleaned.
	inflater  io.ReadCloser
	deflaters map[int]*flate.Writer
	// packed is the number of parts deflate has compressed.
	packed int
}

// The levels above the fastest clear 650 KB of tables for each part, which takes far longer
// than a part of a few bytes itself. An archive of archives can hold a million of them, so
// after slowParts parts the small ones use the fastest level.
const (
	slowParts = 10000
	smallPart = 4096
)

// inflate returns a reader of the deflate stream in data, valid until the next call.
func (s *jobShared) inflate(data []byte) io.Reader {
	if s.inflater == nil {
		s.inflater = flate.NewReader(bytes.NewReader(data))
	} else if err := s.inflater.(flate.Resetter).Reset(bytes.NewReader(data), nil); err != nil {
		s.inflater = flate.NewReader(bytes.NewReader(data))
	}
	return s.inflater
}

// deflate compresses plain at the given level. A reused writer gives the same bytes as
// a new one.
func (j *job) deflate(level int, plain []byte) ([]byte, error) {
	if j.shared.packed++; j.shared.packed > slowParts && len(plain) < smallPart {
		level = flate.BestSpeed
	}
	var buf bytes.Buffer
	w := j.shared.deflaters[level]
	if w == nil {
		var err error
		if w, err = flate.NewWriter(&buf, level); err != nil {
			return nil, err
		}
		if j.shared.deflaters == nil {
			j.shared.deflaters = map[int]*flate.Writer{}
		}
		j.shared.deflaters[level] = w
	} else {
		w.Reset(&buf)
	}
	if err := j.compress(w, plain); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// compress writes plain to a compressor and closes it. It writes in parts and looks at
// the context between them, because the best level needs seconds for a large file.
func (j *job) compress(w io.WriteCloser, plain []byte) error {
	const part = 64 << 10
	for len(plain) > 0 {
		if err := j.ctx.Err(); err != nil {
			return err
		}
		n := min(part, len(plain))
		if _, err := w.Write(plain[:n]); err != nil {
			return err
		}
		plain = plain[n:]
	}
	return w.Close()
}

// reach records err as the limit the call reached, if it is the first, and returns it.
func (s *jobShared) reach(err error) error {
	if s.limit == nil {
		s.limit = err
	}
	return err
}

func newJob(ctx context.Context, opts Options, format Format) *job {
	probe := &jobShared{nodes: new(int64)}
	probe.probe = probe // a detection inside a detection uses the same budget
	return &job{ctx: ctx, opts: opts, format: format, shared: &jobShared{nodes: new(int64), probe: probe}}
}

// trial starts a job for a pass over the same file whose result may be thrown away.
// It starts from what the call has used so far. What the trial uses is not charged to
// the call, so a file that is read in two passes has the same limits as one read once.
func (j *job) trial() *job {
	t := newJob(j.ctx, j.opts, j.format)
	t.depth = j.depth
	t.localRef = j.localRef
	used, probe := *j.shared, *j.shared.probe
	used.probe, probe.probe = &probe, &probe
	t.shared = &used
	return t
}

// detection starts a job that names the format of data. Decompression it does is
// limited for the whole call, like the cleaning itself.
func (j *job) detection(format Format) *job {
	t := newJob(j.ctx, j.opts, format)
	t.shared = j.shared.probe
	return t
}

// child starts a job for a file embedded in this one (an archive member, an
// image in a document). It refuses the call when the nesting is too deep.
func (j *job) child(format Format) (*job, error) {
	if j.depth+1 > j.opts.MaxDepth {
		return nil, fmt.Errorf("%w: nesting deeper than %d", ErrLimit, j.opts.MaxDepth)
	}
	c := newJob(j.ctx, j.opts, format)
	c.depth = j.depth + 1
	c.shared = j.shared
	c.localRef = j.localRef
	return c, nil
}

// addDecompressed charges n bytes of decompressed data to the call. It refuses
// the call when the total would pass MaxDecompressedBytes.
func (j *job) addDecompressed(n int64) error {
	// Compared before adding, so a size from the file near 2^63 cannot wrap around.
	if n > j.opts.MaxDecompressedBytes-j.shared.decompressed {
		return j.shared.reach(fmt.Errorf("%w: decompressed data exceeds %d bytes", ErrLimit, j.opts.MaxDecompressedBytes))
	}
	j.shared.decompressed += n
	return nil
}

// readDecompressed reads a decompressor to its end and charges what it gives. It stops
// at the call's limit. The bytes read before an error are charged and returned with it.
func (j *job) readDecompressed(r io.Reader) ([]byte, error) {
	if j.shared.limit != nil {
		return nil, j.shared.limit
	}
	left := j.opts.MaxDecompressedBytes - j.shared.decompressed
	out, err := io.ReadAll(io.LimitReader(ctxReader{j.ctx, r}, left+1))
	if lerr := j.addDecompressed(int64(len(out))); lerr != nil {
		return nil, lerr
	}
	if cerr := j.ctx.Err(); cerr != nil {
		return nil, cerr
	}
	return out, err
}

// stopped returns the error that ends the whole call: a limit it reached, or its
// context being done. It is nil when a failed part is only a damaged part.
func (j *job) stopped() error {
	if j.shared.limit != nil {
		return j.shared.limit
	}
	return j.ctx.Err()
}

// ctxReader is a reader that stops when the context is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// reuseFactor is how often the average byte of a file may be read through its tables.
// A normal file is read a few times at most.
const reuseFactor = 8

// reuse charges n bytes that a table of the file makes the cleaner read, copy or
// allocate. Offsets in a table can name the same bytes any number of times, so without
// this a small file can ask for gigabytes. The limit grows with the file and with what
// it decompresses to, so normal files of any size stay far below it.
func (j *job) reuse(n int64) error {
	limit := j.opts.MaxDecompressedBytes + reuseFactor*(j.shared.input+j.shared.decompressed)
	if n > limit-j.shared.reused {
		return j.shared.reach(fmt.Errorf("%w: the file refers to the same bytes too often (more than %d bytes in all)", ErrLimit, limit))
	}
	j.shared.reused += n
	return nil
}

// freeNodes and nodesPerByte say how many XML nodes a call may read: freeNodes, and
// nodesPerByte more for each byte of the file as it is stored.
const (
	freeNodes    = 1 << 20
	nodesPerByte = 8
)

// countNode is called for each token an XML parser reads, in every pass over a document.
// MaxEntries is for one document and an archive can hold thousands. A node takes up to
// 300 bytes of memory but can be four bytes of a member that is packed a thousand times,
// so the number allowed grows with the file as it is stored. Text packs about ten times
// and a node with its text is seldom under ten bytes. The densest real file found, a book
// of formulas, has three nodes for each byte in all passes together.
func (j *job) countNode(tok xml.Token) error {
	// The unit is a quarter of a node, which is about what an attribute takes.
	switch t := tok.(type) {
	case xml.StartElement:
		*j.shared.nodes += 4 + int64(len(t.Attr))
	case xml.EndElement:
	default:
		*j.shared.nodes += 4
	}
	return j.checkNodes()
}

// countCSS is countNode for the rules and declarations of a style sheet. A short rule
// packs as well as an element does.
func (j *job) countCSS() error {
	*j.shared.nodes += 4
	return j.checkNodes()
}

// checkNodes refuses the call when it has read more nodes than its size allows.
func (j *job) checkNodes() error {
	if limit := freeNodes + nodesPerByte*j.shared.input; *j.shared.nodes/4 > limit {
		return j.shared.reach(fmt.Errorf("%w: more than %d XML nodes and CSS rules in all", ErrLimit, limit))
	}
	return j.ctx.Err()
}

// tick is called once per box, chunk, segment or entry. It stops the work when
// the caller's context is done or a limit was reached, and it checks
// the entry limit, so a file with millions of tiny entries cannot run unbounded.
func (j *job) tick() error {
	if j.shared.limit != nil {
		return j.shared.limit
	}
	j.ticks++
	if j.ticks > j.opts.MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrLimit, j.opts.MaxEntries)
	}
	return j.ctx.Err()
}

// remove records count items of kind dropped from location. Findings with the
// same kind and location are merged, so the report stays short.
func (j *job) remove(kind Kind, location string, count int) {
	j.addRemoved(Finding{Kind: kind, Location: location, Count: count})
}

// removeValue records a removed text value. The text is kept in the report only
// when Options.IncludeValues is set.
func (j *job) removeValue(kind Kind, location string, value string) {
	f := Finding{Kind: kind, Location: location, Count: 1}
	if j.opts.IncludeValues {
		f.Value = value
	}
	j.addRemoved(f)
}

// keep records count items kept on purpose, with the reason in location.
func (j *job) keep(kind Kind, location string, count int) {
	j.addKept(Finding{Kind: kind, Location: location, Count: count})
}

// report returns a copy of the findings, so the caller cannot alter the job.
func (j *job) report() Report {
	r := Report{Format: j.format}
	r.Removed = append([]Finding(nil), j.removed...)
	r.Kept = append([]Finding(nil), j.kept...)
	return r
}

// findKey identifies a finding for merging: its kind and location.
type findKey struct {
	kind Kind
	loc  string
}

// addRemoved merges f into the removed findings: a finding with the same kind
// and location is added to, otherwise f is appended.
func (j *job) addRemoved(f Finding) {
	if j.ridx == nil {
		j.ridx = map[findKey]int{}
	}
	j.removed = mergeFinding(j.removed, j.ridx, f)
}

// addKept is addRemoved for the kept findings.
func (j *job) addKept(f Finding) {
	if j.kidx == nil {
		j.kidx = map[findKey]int{}
	}
	j.kept = mergeFinding(j.kept, j.kidx, f)
}

// mergeFinding adds f to list, or to the existing finding with the same key, which
// idx locates. The index is kept in step with list.
func mergeFinding(list []Finding, idx map[findKey]int, f Finding) []Finding {
	k := findKey{f.Kind, f.Location}
	if i, ok := idx[k]; ok {
		list[i].Count += f.Count
		if list[i].Value == "" {
			list[i].Value = f.Value
		}
		return list
	}
	idx[k] = len(list)
	return append(list, f)
}

// absorb adds the findings of a job that ran a trial pass, so the trial's
// result is the result of this job.
func (j *job) absorb(t *job) {
	if t.shared.limit != nil {
		_ = j.shared.reach(t.shared.limit)
	}
	for _, f := range t.removed {
		j.addRemoved(f)
	}
	for _, f := range t.kept {
		j.addKept(f)
	}
}
