package clean

import (
	"context"
	"fmt"
)

// job carries one Clean call: its options, its context and the findings made
// so far. A job is used by one goroutine only and is discarded after the call.
type job struct {
	ctx     context.Context
	opts    Options
	format  Format
	removed []Finding
	kept    []Finding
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
	decompressed int64
}

func newJob(ctx context.Context, opts Options, format Format) *job {
	return &job{ctx: ctx, opts: opts, format: format, shared: &jobShared{}}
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
	return c, nil
}

// addDecompressed charges n bytes of decompressed data to the call. It refuses
// the call when the total would pass MaxDecompressedBytes.
func (j *job) addDecompressed(n int64) error {
	j.shared.decompressed += n
	if j.shared.decompressed > j.opts.MaxDecompressedBytes {
		return fmt.Errorf("%w: decompressed data exceeds %d bytes", ErrLimit, j.opts.MaxDecompressedBytes)
	}
	return nil
}

// tick is called once per box, chunk, segment or entry. It stops the work when
// the caller's context is done, and every few thousand steps it also checks the
// entry limit, so a file with millions of tiny entries cannot run unbounded.
func (j *job) tick() error {
	j.ticks++
	if j.ticks > j.opts.MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrLimit, j.opts.MaxEntries)
	}
	if j.ticks&1023 == 0 {
		return j.ctx.Err()
	}
	return nil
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

// keepValue records a kept text value. The text is shown in the report only when
// Options.IncludeValues is set, so it is not printed by default.
func (j *job) keepValue(kind Kind, location string, value string) {
	f := Finding{Kind: kind, Location: location, Count: 1}
	if j.opts.IncludeValues {
		f.Value = value
	}
	j.addKept(f)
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
	for _, f := range t.removed {
		j.addRemoved(f)
	}
	for _, f := range t.kept {
		j.addKept(f)
	}
}
