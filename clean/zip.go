package clean

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ZIP signatures and fixed sizes (APPNOTE.TXT, section 4.3).
const (
	zipLocalSig   = 0x04034b50
	zipCentralSig = 0x02014b50
	zipEndSig     = 0x06054b50
	zipZip64Sig   = 0x07064b50 // ZIP64 end locator
	zipZip64End   = 0x06064b50 // ZIP64 end of central directory record
	zip64RecLen   = 56         // the record, with no extensible data
	zip64LocLen   = 20
	zipLocalLen   = 30
	zipCentralLen = 46
	zipEndLen     = 22
)

// zipFixedDate is the DOS date and time written for every member: zero, which
// records no time. Real times are removed, and the report says so.
const zipFixedDate = 0

// zipMember is one archive member as its central directory entry describes it.
// data is the stored (compressed) bytes, a view into the archive.
type zipMember struct {
	name    string
	flags   uint16
	method  uint16
	crc     uint32
	csize   uint32
	usize   uint32
	madeBy  uint16
	needVer uint16
	dosTime uint16
	dosDate uint16
	intAttr uint16
	extAttr uint32
	extra   []byte
	comment []byte
	data    []byte
	// fields the rewrite needs to reproduce the member: the local header is
	// rebuilt from these, not copied.
	locOff int
}

// zipArchive is a parsed archive: its members in directory order, the archive
// comment, and how many bytes the directory does not describe.
type zipArchive struct {
	members    []zipMember
	comment    []byte
	afterEnd   int  // bytes after the end record and its comment
	unreferred int  // bytes between members or the directory that no member uses
	zip64      bool // the input carried ZIP64 records; the output does too
}

// cleanZIP rewrites a ZIP archive. Members are cleaned by their content: a
// member that is a known format goes through the same cleaners as a file of its
// own. A member that cannot be cleaned is kept unchanged and listed under Kept.
// Timestamps, extra fields, comments and the bytes the directory does not
// describe are removed and reported. The archive must be unencrypted,
// single-disk, not ZIP64, and free of duplicate or unsafe member names.
func cleanZIP(j *job, data []byte) ([]byte, error) {
	arc, err := parseZIP(j, data)
	if err != nil {
		return nil, err
	}
	// XPS packages also carry [Content_Types].xml, so the document refusal is
	// checked first. Office packages are not in documentPackage.
	if kind := documentPackage(arc.members); kind != "" {
		return nil, fmt.Errorf("%w: %s document (a ZIP package this version cannot clean)", ErrUnsupported, kind)
	}
	if isOOXMLPackage(arc.members) {
		return cleanOOXML(j, data, arc)
	}
	if len(arc.comment) > 0 {
		j.remove(KindComment, "ZIP archive comment", 1)
	}
	if arc.afterEnd > 0 {
		j.remove(KindTrailing, "bytes after the ZIP end record", arc.afterEnd)
	}
	if arc.unreferred > 0 {
		j.remove(KindTrailing, "bytes the ZIP directory does not describe", arc.unreferred)
	}
	out := make([]zipOut, 0, len(arc.members))
	for _, m := range arc.members {
		reportZIPMetadata(j, m)
		o, err := cleanZIPMember(j, m)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return zipWrite(out, arc.zip64)
}

// isOOXMLPackage reports whether the archive has the [Content_Types].xml part of
// an Office Open XML document. Such a package is cleaned by ooxml.go.
func isOOXMLPackage(members []zipMember) bool {
	for _, m := range members {
		if asciiUpperEqual(m.name, "[CONTENT_TYPES].XML") {
			return true
		}
	}
	return false
}

// documentPackage names the document format whose marker member is at the root of
// the archive, or returns "" for a plain archive. Such a file keeps its author,
// dates and history in members the plain ZIP cleaner leaves alone, so it must
// not be reported as cleaned.
func documentPackage(members []zipMember) string {
	// XPS and OXPS parts are looked for first, in every member: an XPS package
	// usually also has [Content_Types].xml, which alone would read as Office.
	for _, m := range members {
		name := strings.ToLower(m.name)
		if strings.HasSuffix(name, ".fdseq") || strings.HasSuffix(name, ".fdoc") || strings.HasSuffix(name, ".fpage") {
			return "XPS or OXPS"
		}
	}
	for _, m := range members {
		name := strings.ToLower(m.name)
		switch {
		case name == "mimetype", name == "meta-inf/container.xml", name == "meta-inf/manifest.xml":
			return "OpenDocument or EPUB"
		case name == "index.zip", strings.HasPrefix(name, "index/") && strings.HasSuffix(name, ".iwa"):
			return "iWork"
		}
	}
	return ""
}

// zipOut is one member as it will be written: its directory fields and the
// stored bytes.
type zipOut struct {
	m     zipMember
	data  []byte
	crc   uint32
	csize uint32
	usize uint32
}

// cleanZIPMember cleans one member. A member that is a known format is cleaned
// as a file of its own. A member that is not a known format, or that cannot be
// cleaned, is kept byte for byte and listed under Kept with its name. Only a
// resource limit, a cancelled context or a CRC failure refuses the archive.
func cleanZIPMember(j *job, m zipMember) (zipOut, error) {
	keep := func(reason string) zipOut {
		j.keep(KindUnknownBlock, "ZIP member kept without cleaning ("+reason+"): "+reportName(m.name), 1)
		return zipOut{m: m, data: m.data, crc: m.crc, csize: m.csize, usize: m.usize}
	}
	plain, err := zipInflate(j, m)
	if err != nil {
		return zipOut{}, err
	}
	if plain == nil {
		return keep("compression method not supported"), nil
	}
	cleaned, sub, err := cleanEmbedded(j, plain)
	switch {
	case err == nil:
		mergeMemberReport(j, m.name, sub.report())
		stored, err := zipDeflate(j, m.method, cleaned)
		if err != nil {
			return zipOut{}, err
		}
		return zipOut{m: m, data: stored, crc: checksumIEEE(cleaned), csize: uint32(len(stored)), usize: uint32(len(cleaned))}, nil
	case errors.Is(err, ErrUnsupported):
		return keep("type not supported"), nil
	case errors.Is(err, ErrMalformed), errors.Is(err, ErrEncrypted):
		return keep("could not be cleaned: " + err.Error()), nil
	default:
		return zipOut{}, err
	}
}

// parseZIP reads the end record, the central directory and the local headers,
// and checks that every member's local header agrees with its directory entry.
func parseZIP(j *job, data []byte) (*zipArchive, error) {
	if len(data) < zipEndLen {
		return nil, fmt.Errorf("%w: ZIP is too short", ErrMalformed)
	}
	eocd := -1
	lowest := len(data) - zipEndLen - 0xFFFF
	if lowest < 0 {
		lowest = 0
	}
	for p := len(data) - zipEndLen; p >= lowest; p-- {
		if le32(data, p) != zipEndSig {
			continue
		}
		if p+zipEndLen+int(le16(data, p+20)) <= len(data) {
			eocd = p
			break
		}
	}
	if eocd < 0 {
		return nil, fmt.Errorf("%w: no ZIP end record", ErrMalformed)
	}
	if le16(data, eocd+4) != 0 || le16(data, eocd+6) != 0 {
		return nil, fmt.Errorf("%w: multi-disk ZIP archives are not supported", ErrUnsupported)
	}
	commentLen := int(le16(data, eocd+20))
	count, _, cdOff, cdEnd, z64, err := zipDirectory(data, eocd)
	if err != nil {
		return nil, err
	}
	if count > j.opts.MaxEntries {
		return nil, fmt.Errorf("%w: %d members, limit %d", ErrLimit, count, j.opts.MaxEntries)
	}
	if cdEnd > eocd || cdOff > cdEnd {
		return nil, fmt.Errorf("%w: central directory lies outside the file", ErrMalformed)
	}
	arc := &zipArchive{
		zip64:    z64,
		comment:  append([]byte(nil), data[eocd+zipEndLen:eocd+zipEndLen+commentLen]...),
		afterEnd: len(data) - (eocd + zipEndLen + commentLen),
	}
	seen := make(map[string]bool, count)
	type span struct{ start, end int }
	var spans []span
	pos := cdOff
	for i := 0; i < count; i++ {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos+zipCentralLen > cdEnd || le32(data, pos) != zipCentralSig {
			return nil, fmt.Errorf("%w: bad central directory entry", ErrMalformed)
		}
		m, next, err := readCentral(data, pos, cdEnd)
		if err != nil {
			return nil, err
		}
		if seen[m.name] {
			return nil, fmt.Errorf("%w: duplicate member name", ErrMalformed)
		}
		seen[m.name] = true
		if err := checkLocal(data, &m, cdOff); err != nil {
			return nil, err
		}
		end := m.locOff + zipLocalLen + len(m.name) + int(le16(data, m.locOff+28)) + int(m.csize)
		spans = append(spans, span{m.locOff, end})
		arc.members = append(arc.members, m)
		pos = next
	}
	if pos != cdEnd {
		return nil, fmt.Errorf("%w: central directory size does not match its entries", ErrMalformed)
	}
	sort.Slice(spans, func(a, b int) bool { return spans[a].start < spans[b].start })
	used := cdEnd - cdOff + zipEndLen + commentLen
	if z64 {
		used += zip64RecLen + zip64LocLen
	}
	for i, s := range spans {
		if i > 0 && s.start < spans[i-1].end {
			return nil, fmt.Errorf("%w: ZIP members overlap", ErrMalformed)
		}
		used += s.end - s.start
	}
	arc.unreferred = len(data) - used - arc.afterEnd
	if arc.unreferred < 0 {
		return nil, fmt.Errorf("%w: ZIP regions overlap", ErrMalformed)
	}
	return arc, nil
}

// readCentral reads the central directory entry at pos and returns the member
// and the offset of the next entry.
func readCentral(data []byte, pos, cdEnd int) (zipMember, int, error) {
	nlen := int(le16(data, pos+28))
	xlen := int(le16(data, pos+30))
	clen := int(le16(data, pos+32))
	next := pos + zipCentralLen + nlen + xlen + clen
	if next > cdEnd {
		return zipMember{}, 0, fmt.Errorf("%w: central directory entry runs past its end", ErrMalformed)
	}
	m := zipMember{
		madeBy:  le16(data, pos+4),
		needVer: le16(data, pos+6),
		flags:   le16(data, pos+8),
		dosTime: le16(data, pos+12),
		dosDate: le16(data, pos+14),
		method:  le16(data, pos+10),
		crc:     le32(data, pos+16),
		csize:   le32(data, pos+20),
		usize:   le32(data, pos+24),
		intAttr: le16(data, pos+36),
		extAttr: le32(data, pos+38),
		locOff:  int(le32(data, pos+42)),
		name:    string(data[pos+zipCentralLen : pos+zipCentralLen+nlen]),
		extra:   data[pos+zipCentralLen+nlen : pos+zipCentralLen+nlen+xlen],
		comment: data[pos+zipCentralLen+nlen+xlen : next],
	}
	if m.usize == 0xFFFFFFFF || m.csize == 0xFFFFFFFF || m.locOff == 0xFFFFFFFF {
		if err := zip64CentralSizes(data, &m); err != nil {
			return zipMember{}, 0, err
		}
	}
	if m.flags&1 != 0 {
		return zipMember{}, 0, ErrEncrypted
	}
	if !safeZIPName(m.name) {
		return zipMember{}, 0, fmt.Errorf("%w: unsafe member name", ErrMalformed)
	}
	return m, next, nil
}

// checkLocal checks the local header of m against its directory entry and
// locates its stored data. The data must end before the central directory.
func checkLocal(data []byte, m *zipMember, cdOff int) error {
	loc := m.locOff
	if loc < 0 || loc+zipLocalLen > cdOff || le32(data, loc) != zipLocalSig {
		return fmt.Errorf("%w: local header does not match its directory entry", ErrMalformed)
	}
	nlen := int(le16(data, loc+26))
	xlen := int(le16(data, loc+28))
	if loc+zipLocalLen+nlen > cdOff || string(data[loc+zipLocalLen:loc+zipLocalLen+nlen]) != m.name {
		return fmt.Errorf("%w: local header does not match its directory entry", ErrMalformed)
	}
	if le16(data, loc+8) != m.method {
		return fmt.Errorf("%w: local header method does not match", ErrMalformed)
	}
	if m.flags&8 == 0 {
		if le32(data, loc+14) != m.crc {
			return fmt.Errorf("%w: local header sizes do not match", ErrMalformed)
		}
		lusize, lcsize, err := localSizes(data, loc, nlen, xlen, cdOff)
		if err != nil {
			return err
		}
		if lcsize != uint64(m.csize) || lusize != uint64(m.usize) {
			return fmt.Errorf("%w: local header sizes do not match", ErrMalformed)
		}
	}
	start := loc + zipLocalLen + nlen + xlen
	if start+int(m.csize) > cdOff {
		return fmt.Errorf("%w: member data runs into the central directory", ErrMalformed)
	}
	m.data = data[start : start+int(m.csize)]
	return nil
}

// safeZIPName refuses names that would escape a directory when extracted:
// absolute paths, drive letters, backslashes, NUL bytes and ".." parts.
func safeZIPName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// reportZIPMetadata lists the times, owner ids and extra fields of a member.
func reportZIPMetadata(j *job, m zipMember) {
	if len(m.comment) > 0 {
		j.remove(KindComment, "ZIP member comment", 1)
	}
	for p := 0; p+4 <= len(m.extra); {
		id := le16(m.extra, p)
		n := int(le16(m.extra, p+2))
		p += 4
		if p+n > len(m.extra) {
			break
		}
		switch id {
		case 0x5455, 0x000A, 0x5855:
			j.remove(KindDates, fmt.Sprintf("ZIP extra field 0x%04x (times)", id), 1)
		case 0x7875, 0x7855:
			j.remove(KindDevice, fmt.Sprintf("ZIP extra field 0x%04x (owner ids)", id), 1)
		case 0x0001:
			j.remove(KindStructure, "ZIP64 extra field (sizes and offsets are written as the 32-bit fields)", 1)
		default:
			j.remove(KindUnknownBlock, fmt.Sprintf("ZIP extra field 0x%04x", id), 1)
		}
		p += n
	}
	j.remove(KindDates, "ZIP member times (removed: DOS date and time left zero)", 1)
}

// mergeMemberReport adds a member's findings to the archive report, with the
// member name in the location.
func mergeMemberReport(j *job, name string, r Report) {
	name = reportName(name)
	for _, f := range r.Removed {
		g := f
		g.Location = "member " + name + ": " + f.Location
		j.addRemoved(g)
	}
	for _, f := range r.Kept {
		g := f
		g.Location = "member " + name + ": " + f.Location
		j.addKept(g)
	}
}

// maxReportName is the longest member name written in full in a report. File systems
// allow 255 bytes.
const maxReportName = 255

// reportName shortens a very long member name. The name is repeated for every finding
// in the member, so an archive of small archives with 60000-byte names made a report of
// gigabytes.
func reportName(name string) string {
	if len(name) <= maxReportName {
		return name
	}
	return name[:maxReportName] + "..."
}

// zipInflate returns the uncompressed bytes of m. It returns nil with no error
// for a method this package does not decompress. The result is checked against
// the directory CRC and size, so a damaged member is refused.
func zipInflate(j *job, m zipMember) ([]byte, error) {
	switch m.method {
	case 0:
		if err := j.addDecompressed(int64(len(m.data))); err != nil {
			return nil, err
		}
		if uint32(len(m.data)) != m.usize || checksumIEEE(m.data) != m.crc {
			return nil, fmt.Errorf("%w: stored member fails its CRC", ErrMalformed)
		}
		return m.data, nil
	case 8:
	default:
		return nil, nil
	}
	out, err := j.readDecompressed(j.shared.inflate(m.data))
	if err := j.stopped(); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: member does not inflate", ErrMalformed)
	}
	if uint32(len(out)) != m.usize || checksumIEEE(out) != m.crc {
		return nil, fmt.Errorf("%w: member fails its CRC", ErrMalformed)
	}
	return out, nil
}

// zipDeflate returns the stored bytes for a cleaned member, with the method the
// original used. Deflate is written at the highest level; Go's encoder is
// deterministic, so the same input always gives the same output.
func zipDeflate(j *job, method uint16, plain []byte) ([]byte, error) {
	if method == 0 {
		return plain, nil
	}
	// The best level costs several times the default on large parts (media of
	// tens of megabytes) and saves little on them, so large parts use the default.
	level := flate.BestCompression
	if len(plain) > 1<<20 {
		level = flate.DefaultCompression
	}
	return j.deflate(level, plain)
}

// zipWrite writes the archive: each member's local header and data, the central
// directory and the end record. Every timestamp is zero, the extra
// fields and comments are empty, and the host system is set to a fixed value.
func zipWrite(members []zipOut, zip64 bool) ([]byte, error) {
	if len(members) > 0xFFFF && !zip64 {
		return nil, fmt.Errorf("%w: too many members for ZIP without ZIP64", ErrLimit)
	}
	var out bytes.Buffer
	offsets := make([]int, len(members))
	for i, o := range members {
		m := o.m
		offsets[i] = out.Len()
		out.Write(putLE32(nil, zipLocalSig))
		out.Write(le16Bytes(m.needVer))
		out.Write(le16Bytes(m.flags & 0x0806)) // UTF-8 names and deflate options only
		out.Write(le16Bytes(m.method))
		out.Write(le16Bytes(0))
		out.Write(le16Bytes(zipFixedDate))
		out.Write(putLE32(nil, o.crc))
		out.Write(putLE32(nil, o.csize))
		out.Write(putLE32(nil, o.usize))
		out.Write(le16Bytes(uint16(len(m.name))))
		out.Write(le16Bytes(0))
		out.WriteString(m.name)
		out.Write(o.data)
	}
	cdStart := out.Len()
	for i, o := range members {
		m := o.m
		out.Write(putLE32(nil, zipCentralSig))
		out.Write(le16Bytes((m.madeBy & 0xFF00) | 20))
		out.Write(le16Bytes(m.needVer))
		out.Write(le16Bytes(m.flags & 0x0806))
		out.Write(le16Bytes(m.method))
		out.Write(le16Bytes(0))
		out.Write(le16Bytes(zipFixedDate))
		out.Write(putLE32(nil, o.crc))
		out.Write(putLE32(nil, o.csize))
		out.Write(putLE32(nil, o.usize))
		out.Write(le16Bytes(uint16(len(m.name))))
		out.Write(le16Bytes(0)) // extra field length
		out.Write(le16Bytes(0)) // comment length
		out.Write(le16Bytes(0)) // disk number
		out.Write(le16Bytes(m.intAttr))
		out.Write(putLE32(nil, m.extAttr))
		out.Write(putLE32(nil, uint32(offsets[i])))
		out.WriteString(m.name)
	}
	cdLen := out.Len() - cdStart
	if out.Len()+zipEndLen+zip64RecLen+zip64LocLen > 0xFFFFFFFF && !zip64 {
		return nil, fmt.Errorf("%w: archive too large for ZIP", ErrLimit)
	}
	count := uint16(len(members))
	cdLen32, cdStart32 := uint32(cdLen), uint32(cdStart)
	if zip64 {
		// ZIP64 record directly after the central directory, then its locator,
		// then the end record with sentinel values for the fields the record holds.
		recOff := out.Len()
		out.Write(putLE32(nil, zipZip64End))
		out.Write(binary.LittleEndian.AppendUint64(nil, zip64RecLen-12))
		out.Write(le16Bytes(45))
		out.Write(le16Bytes(45))
		out.Write(putLE32(nil, 0))
		out.Write(putLE32(nil, 0))
		out.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(members))))
		out.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(members))))
		out.Write(binary.LittleEndian.AppendUint64(nil, uint64(cdLen)))
		out.Write(binary.LittleEndian.AppendUint64(nil, uint64(cdStart)))
		out.Write(putLE32(nil, zipZip64Sig))
		out.Write(putLE32(nil, 0))
		out.Write(binary.LittleEndian.AppendUint64(nil, uint64(recOff)))
		out.Write(putLE32(nil, 1))
		count = 0xFFFF
		cdLen32, cdStart32 = 0xFFFFFFFF, 0xFFFFFFFF
	}
	out.Write(putLE32(nil, zipEndSig))
	out.Write(le16Bytes(0))
	out.Write(le16Bytes(0))
	out.Write(le16Bytes(count))
	out.Write(le16Bytes(count))
	out.Write(putLE32(nil, cdLen32))
	out.Write(putLE32(nil, cdStart32))
	out.Write(le16Bytes(0))
	return out.Bytes(), nil
}

// le16Bytes returns v as two little-endian bytes.
func le16Bytes(v uint16) []byte {
	return binary.LittleEndian.AppendUint16(nil, v)
}

// zipLE64 reads a little-endian uint64 at off, returning 0 when out of range.
func zipLE64(b []byte, off int) uint64 {
	if off < 0 || off > len(b)-8 {
		return 0
	}
	return binary.LittleEndian.Uint64(b[off:])
}

// zipDirectory reads the entry count, the central directory size and offset, and
// where the directory ends. Without a ZIP64 locator these are the end record's
// 16 and 32-bit fields. With one, the ZIP64 record gives them. The record must sit
// directly after the central directory and directly before the locator; any other
// layout is refused as unsupported, so no byte of it is treated as data.
func zipDirectory(data []byte, eocd int) (count, cdSize, cdOff, cdEnd int, z64 bool, err error) {
	count16 := int(le16(data, eocd+10))
	size32 := le32(data, eocd+12)
	off32 := le32(data, eocd+16)
	if eocd < zip64LocLen || le32(data, eocd-zip64LocLen) != zipZip64Sig {
		if count16 == 0xFFFF || size32 == 0xFFFFFFFF || off32 == 0xFFFFFFFF {
			return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 values without a ZIP64 record", ErrMalformed)
		}
		cdOff = int(off32)
		cdSize = int(size32)
		return count16, cdSize, cdOff, cdOff + cdSize, false, nil
	}
	loc := eocd - zip64LocLen
	if le32(data, loc+4) != 0 || le32(data, loc+16) != 1 {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: multi-disk ZIP archives are not supported", ErrUnsupported)
	}
	recRaw := zipLE64(data, loc+8)
	if recRaw > uint64(loc) {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 record lies outside the file", ErrMalformed)
	}
	rec := int(recRaw)
	if le32(data, rec) != zipZip64End {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: bad ZIP64 record signature", ErrMalformed)
	}
	if zipLE64(data, rec+4) != zip64RecLen-12 {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 record with extensible data is not supported", ErrUnsupported)
	}
	if rec+zip64RecLen != loc {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 record is not directly before its locator", ErrUnsupported)
	}
	if le32(data, rec+16) != 0 || le32(data, rec+20) != 0 {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: multi-disk ZIP archives are not supported", ErrUnsupported)
	}
	entries := zipLE64(data, rec+24)
	if entries != zipLE64(data, rec+32) {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 entry counts disagree", ErrMalformed)
	}
	size := zipLE64(data, rec+40)
	off := zipLE64(data, rec+48)
	if size > uint64(rec) || off > uint64(rec) || off+size > uint64(rec) {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 directory runs past its record", ErrMalformed)
	}
	if off+size != uint64(rec) {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 record is not directly after the central directory", ErrUnsupported)
	}
	if entries > uint64(math.MaxInt32) {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: ZIP64 entry count %d", ErrLimit, entries)
	}
	if (count16 != 0xFFFF && uint64(count16) != entries) ||
		(size32 != 0xFFFFFFFF && uint64(size32) != size) ||
		(off32 != 0xFFFFFFFF && uint64(off32) != off) {
		return 0, 0, 0, 0, false, fmt.Errorf("%w: end record disagrees with the ZIP64 record", ErrMalformed)
	}
	return int(entries), int(size), int(off), rec, true, nil
}

// zip64Values returns the ZIP64 extra field values in the order they are wanted:
// each true entry in want takes the next value. The field is the first extra
// field with id 0x0001 in extra.
func zip64Values(extra []byte, want ...bool) ([]uint64, error) {
	for p := 0; p+4 <= len(extra); {
		id := le16(extra, p)
		n := int(le16(extra, p+2))
		p += 4
		if p+n > len(extra) {
			break
		}
		if id == 0x0001 {
			vals := make([]uint64, 0, len(want))
			q := p
			for _, w := range want {
				if !w {
					continue
				}
				if q+8 > p+n {
					return nil, fmt.Errorf("%w: ZIP64 extra field is too short", ErrMalformed)
				}
				vals = append(vals, zipLE64(extra, q))
				q += 8
			}
			return vals, nil
		}
		p += n
	}
	return nil, fmt.Errorf("%w: ZIP64 sizes without a ZIP64 extra field", ErrMalformed)
}

// zip64CentralSizes takes the sizes and offset of a member from its ZIP64 extra
// field, for each 32-bit field that holds the sentinel 0xFFFFFFFF. A value must
// lie inside the file; an uncompressed size above 4 GiB is beyond this package.
func zip64CentralSizes(data []byte, m *zipMember) error {
	vals, err := zip64Values(m.extra, m.usize == 0xFFFFFFFF, m.csize == 0xFFFFFFFF, m.locOff == 0xFFFFFFFF)
	if err != nil {
		return err
	}
	i := 0
	if m.usize == 0xFFFFFFFF {
		if vals[i] > 0xFFFFFFFF {
			return fmt.Errorf("%w: member larger than 4 GiB", ErrLimit)
		}
		m.usize = uint32(vals[i])
		i++
	}
	if m.csize == 0xFFFFFFFF {
		if vals[i] > uint64(len(data)) {
			return fmt.Errorf("%w: ZIP64 compressed size runs past the file", ErrMalformed)
		}
		m.csize = uint32(vals[i])
		i++
	}
	if m.locOff == 0xFFFFFFFF {
		if vals[i] > uint64(len(data)) {
			return fmt.Errorf("%w: ZIP64 offset runs past the file", ErrMalformed)
		}
		m.locOff = int(vals[i])
	}
	return nil
}

// localSizes returns the uncompressed and compressed sizes of a local header. A
// 32-bit field holding the sentinel takes its value from the local ZIP64 extra
// field, in the order uncompressed, compressed.
func localSizes(data []byte, loc, nlen, xlen, limit int) (usize, csize uint64, err error) {
	usize = uint64(le32(data, loc+22))
	csize = uint64(le32(data, loc+18))
	if usize != 0xFFFFFFFF && csize != 0xFFFFFFFF {
		return usize, csize, nil
	}
	start := loc + zipLocalLen + nlen
	if start+xlen > limit {
		return 0, 0, fmt.Errorf("%w: local header extra field runs past the directory", ErrMalformed)
	}
	vals, err := zip64Values(data[start:start+xlen], usize == 0xFFFFFFFF, csize == 0xFFFFFFFF)
	if err != nil {
		return 0, 0, err
	}
	i := 0
	if usize == 0xFFFFFFFF {
		usize = vals[i]
		i++
	}
	if csize == 0xFFFFFFFF {
		csize = vals[i]
	}
	return usize, csize, nil
}
