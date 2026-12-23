package clean

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// TAR block and record sizes. A header and every data block are 512 bytes; the
// default blocking factor (20 blocks, 10240 bytes) is also what the output uses.
const (
	tarBlock  = 512
	tarRecord = 10240
)

// tarEntry is one member of a TAR archive after its header records (PAX
// records, GNU long names, old GNU sparse maps) have been applied.
type tarEntry struct {
	name     string
	linkname string
	typ      byte // '0' regular, '1' hard link, '2' symbolic link, '3' character, '4' block, '5' directory, '6' FIFO
	mode     int64
	data     []byte // regular file content; a sparse file is expanded to its full size
}

// tarHeader holds the fields of one 512-byte header block that the cleaner reads.
type tarHeader struct {
	name     string
	linkname string
	typ      byte
	mode     int64
	size     int64
	gnu      bool // GNU magic "ustar  \x00"; atime, ctime and sparse fields are used
	posix    bool // POSIX magic "ustar\x0000"; the prefix field is used
	atime    int64
	ctime    int64
	sparse   []tarSparse // old GNU sparse map (typ 'S')
	extended bool        // the header is followed by sparse extension blocks
	realsize int64
	owner    bool // uid, gid, uname or gname is set
	dates    bool // mtime is set
	devices  bool // device major or minor is set
}

// tarSparse is one stored region of a sparse file: numbytes bytes at offset.
type tarSparse struct {
	offset, numbytes int64
}

// tarPending holds the PAX and GNU overrides that apply to the next entry.
type tarPending struct {
	path     *string
	linkpath *string
	size     *int64
	longName *string
	longLink *string
}

// parseTAR reads every entry of an archive. It checks each header checksum,
// refuses what it cannot rewrite safely, and reports the header fields and PAX
// records it drops. It returns the entries in archive order.
func parseTAR(j *job, data []byte) ([]tarEntry, error) {
	var entries []tarEntry
	var pend tarPending
	pos := 0
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if pos == len(data) {
			break
		}
		if len(data)-pos < tarBlock {
			return nil, fmt.Errorf("%w: TAR ends inside a header block", ErrMalformed)
		}
		block := data[pos : pos+tarBlock]
		if isZeroBlock(block) {
			if err := tarEnd(j, data, pos); err != nil {
				return nil, err
			}
			break
		}
		h, err := readTARHeader(block)
		if err != nil {
			return nil, err
		}
		pos += tarBlock
		if h.typ == 'S' {
			if pos, err = readSparseExtensions(j, data, pos, &h); err != nil {
				return nil, err
			}
		}
		size := h.size
		if pend.size != nil {
			size = *pend.size
		}
		if size < 0 || size > int64(len(data)-pos) {
			return nil, fmt.Errorf("%w: TAR entry runs past the end of the file", ErrMalformed)
		}
		body := data[pos : pos+int(size)]
		padded := roundUp(int64(size), tarBlock)
		if int64(len(data)-pos) < padded {
			return nil, fmt.Errorf("%w: TAR entry data is not followed by its block padding", ErrMalformed)
		}
		pos += int(padded)
		done, err := applyTARRecord(j, &h, body, &pend, &entries)
		if err != nil {
			return nil, err
		}
		if done {
			pend = tarPending{}
		}
	}
	return entries, nil
}

// applyTARRecord handles one header and its body. Header records (x, g, L, K,
// V) update pend or are reported and dropped; a member is appended to entries.
// It returns true when the member consumed the pending overrides.
func applyTARRecord(j *job, h *tarHeader, body []byte, pend *tarPending, entries *[]tarEntry) (bool, error) {
	switch h.typ {
	case 'x':
		recs, err := parsePAXRecords(body)
		if err != nil {
			return false, err
		}
		for _, r := range recs {
			if err := applyPAXRecord(j, r, pend, "member"); err != nil {
				return false, err
			}
		}
		return false, nil
	case 'g':
		recs, err := parsePAXRecords(body)
		if err != nil {
			return false, err
		}
		for _, r := range recs {
			if r.key == "path" || r.key == "linkpath" || r.key == "size" || isPAXSparseKey(r.key) {
				return false, fmt.Errorf("%w: TAR global PAX header sets a member field (%s)", ErrUnsupported, r.key)
			}
		}
		if len(recs) > 0 {
			j.remove(KindUnknownBlock, "TAR global PAX header (every record)", len(recs))
		}
		return false, nil
	case 'L':
		if pend.longName != nil || pend.path != nil {
			return false, fmt.Errorf("%w: TAR entry has two names; readers disagree on which applies", ErrMalformed)
		}
		name := cString(body)
		pend.longName = &name
		return false, nil
	case 'K':
		if pend.longLink != nil || pend.linkpath != nil {
			return false, fmt.Errorf("%w: TAR entry has two link targets", ErrMalformed)
		}
		link := cString(body)
		pend.longLink = &link
		return false, nil
	case 'V':
		j.remove(KindUnknownBlock, "TAR volume label", 1)
		return false, nil
	case 'M', 'N', 'D':
		return false, fmt.Errorf("%w: TAR entry type %q (multi-volume, old GNU names or dump directory)", ErrUnsupported, h.typ)
	}
	e := tarEntry{mode: h.mode, typ: h.typ}
	e.name = h.name
	if pend.longName != nil {
		e.name = *pend.longName
	}
	if pend.path != nil {
		e.name = *pend.path
	}
	e.linkname = h.linkname
	if pend.longLink != nil {
		e.linkname = *pend.longLink
	}
	if pend.linkpath != nil {
		e.linkname = *pend.linkpath
	}
	reportTARHeader(j, h)
	switch h.typ {
	case '0', '7', 'S':
		e.typ = '0'
		if h.typ == '7' {
			j.remove(KindStructure, "TAR contiguous file type (written as a regular file)", 1)
		}
		if h.typ == 'S' {
			data, err := expandSparse(j, h, body)
			if err != nil {
				return false, err
			}
			e.data = data
		} else {
			e.data = body
		}
	case '3', '4', '6':
		// A device or FIFO entry is refused: its device numbers cannot be kept
		// exactly, and zeroing them would change what the entry describes.
		return false, fmt.Errorf("%w: TAR entry type %q (device or FIFO)", ErrUnsupported, h.typ)
	case '1', '2', '5':
		if len(body) != 0 {
			return false, fmt.Errorf("%w: TAR entry of type %q carries data", ErrMalformed, h.typ)
		}
	default:
		return false, fmt.Errorf("%w: TAR entry type %q", ErrUnsupported, h.typ)
	}
	if err := safeTARName(e.name); err != nil {
		return false, err
	}
	if e.typ == '1' || e.typ == '2' {
		if err := safeTARLinkName(e.linkname); err != nil {
			return false, err
		}
	}
	*entries = append(*entries, e)
	return true, nil
}

// reportTARHeader lists the owner, time and device fields the output drops.
func reportTARHeader(j *job, h *tarHeader) {
	if h.owner {
		j.remove(KindDevice, "TAR owner ids and names (uid, gid, uname, gname)", 1)
	}
	if h.dates {
		j.remove(KindDates, "TAR modification time", 1)
	}
	if h.gnu && (h.atime != 0 || h.ctime != 0) {
		j.remove(KindDates, "TAR GNU access and change times", 1)
	}
	if h.devices {
		j.remove(KindDevice, "TAR device numbers (zeroed)", 1)
	}
}

// tarEnd checks what follows the first zero block. The archive ends with a
// second zero block or at the end of the file; anything after that is dropped
// and reported. A non-zero block after the first zero block is refused.
func tarEnd(j *job, data []byte, pos int) error {
	rest := data[pos:]
	if len(rest) == tarBlock {
		return fmt.Errorf("%w: TAR ends with a single zero block", ErrMalformed)
	}
	if len(rest) < 2*tarBlock {
		return fmt.Errorf("%w: TAR ends inside its second zero block", ErrMalformed)
	}
	if !isZeroBlock(rest[tarBlock : 2*tarBlock]) {
		return fmt.Errorf("%w: zero block inside the TAR archive", ErrMalformed)
	}
	// Zero bytes after the end are blocking padding, which the output rewrites
	// anyway. Anything else after the end is data that is dropped and reported.
	if extra := rest[2*tarBlock:]; !isZeroBlock(extra) {
		j.remove(KindTrailing, "bytes after the TAR end-of-archive blocks", len(extra))
	}
	return nil
}

// readTARHeader checks the checksum of one header block and reads its fields.
// Octal numbers and GNU base-256 numbers are both accepted.
func readTARHeader(block []byte) (tarHeader, error) {
	var h tarHeader
	unsigned, signed := tarChecksums(block)
	want, err := tarNumber(block[148:156])
	if err != nil {
		return h, err
	}
	if want != unsigned && want != signed {
		return h, fmt.Errorf("%w: TAR header checksum does not match", ErrMalformed)
	}
	h.typ = block[156]
	if h.typ == 0 {
		h.typ = '0'
	}
	h.posix = bytes.Equal(block[257:265], []byte("ustar\x0000"))
	h.gnu = bytes.Equal(block[257:265], []byte("ustar  \x00"))
	h.name = cString(block[0:100])
	if h.posix {
		if prefix := cString(block[345:500]); prefix != "" {
			h.name = prefix + "/" + h.name
		}
	}
	h.linkname = cString(block[157:257])
	if h.mode, err = tarNumber(block[100:108]); err != nil {
		return h, err
	}
	h.mode &= 07777
	if h.size, err = tarNumber(block[124:136]); err != nil {
		return h, err
	}
	// Owner, time and device fields are dropped on output, so a value that does
	// not read as a number is only checked for being non-zero.
	h.owner = nonZeroField(block[108:116]) || nonZeroField(block[116:124]) ||
		anyByte(block[265:297]) || anyByte(block[297:329])
	h.dates = nonZeroField(block[136:148])
	h.devices = nonZeroField(block[329:337]) || nonZeroField(block[337:345])
	if h.gnu {
		h.dates = h.dates || nonZeroField(block[345:357]) || nonZeroField(block[357:369])
		// Old pre-1.8 Go writers put a name prefix in these bytes under the GNU
		// magic. Readers disagree on the name, so text here is refused.
		for _, f := range [][]byte{block[345:357], block[357:369]} {
			if _, err := tarNumber(f); err != nil && anyByte(f) {
				return h, fmt.Errorf("%w: GNU header time field holds text; readers disagree on the name", ErrMalformed)
			}
		}
		h.atime, _ = tarNumber(block[345:357])
		h.ctime, _ = tarNumber(block[357:369])
	}
	if h.typ == 'S' {
		// Old GNU sparse: the map, the extension flag and the real size.
		if h.sparse, err = readSparseMap(block[386:482]); err != nil {
			return h, err
		}
		h.extended = block[482] != 0
		if h.realsize, err = tarNumber(block[483:495]); err != nil {
			return h, err
		}
	}
	if h.size < 0 {
		return h, fmt.Errorf("%w: TAR size is negative", ErrMalformed)
	}
	return h, nil
}

// anyByte reports whether a text field has a byte other than NUL.
func anyByte(field []byte) bool {
	for _, c := range field {
		if c != 0 {
			return true
		}
	}
	return false
}

// nonZeroField reports whether a numeric header field holds a value other than
// zero. A field that does not read as a number counts as set when it has any
// byte other than NUL or space, so odd data is reported rather than hidden.
func nonZeroField(field []byte) bool {
	if v, err := tarNumber(field); err == nil {
		return v != 0
	}
	for _, c := range field {
		if c != 0 && c != ' ' {
			return true
		}
	}
	return false
}

// tarChecksums returns the unsigned and signed sums of a header block with its
// checksum field read as spaces, as the TAR format defines them.
func tarChecksums(block []byte) (unsigned, signed int64) {
	for i, c := range block {
		b := c
		if i >= 148 && i < 156 {
			b = ' '
		}
		unsigned += int64(b)
		signed += int64(int8(b))
	}
	return unsigned, signed
}

// tarNumber reads an octal field (NUL or space terminated) or a GNU base-256
// field (high bit set). A negative base-256 value is refused.
func tarNumber(field []byte) (int64, error) {
	if len(field) > 0 && field[0]&0x80 != 0 {
		if field[0]&0x40 != 0 {
			return 0, fmt.Errorf("%w: negative TAR number", ErrMalformed)
		}
		var v int64
		for i, c := range field {
			if i == 0 {
				c &= 0x7f
			}
			if v > (1<<55)-1 {
				return 0, fmt.Errorf("%w: TAR number too large", ErrMalformed)
			}
			v = v<<8 | int64(c)
		}
		return v, nil
	}
	i := 0
	for i < len(field) && field[i] == ' ' {
		i++
	}
	var v int64
	for ; i < len(field) && field[i] != 0 && field[i] != ' '; i++ {
		c := field[i]
		if c < '0' || c > '7' {
			return 0, fmt.Errorf("%w: TAR octal field has a bad digit", ErrMalformed)
		}
		if v > (1<<58)-1 {
			return 0, fmt.Errorf("%w: TAR number too large", ErrMalformed)
		}
		v = v<<3 | int64(c-'0')
	}
	for ; i < len(field); i++ {
		if field[i] != 0 && field[i] != ' ' {
			return 0, fmt.Errorf("%w: TAR octal field has trailing data", ErrMalformed)
		}
	}
	return v, nil
}

// cString returns the bytes up to the first NUL.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// isZeroBlock reports whether every byte of block is zero.
func isZeroBlock(block []byte) bool {
	for _, c := range block {
		if c != 0 {
			return false
		}
	}
	return true
}

// roundUp returns n rounded up to a multiple of unit.
func roundUp(n, unit int64) int64 {
	return (n + unit - 1) / unit * unit
}

// readSparseMap reads up to four old GNU sparse entries from a header.
func readSparseMap(field []byte) ([]tarSparse, error) {
	var out []tarSparse
	for i := 0; i+24 <= len(field); i += 24 {
		if field[i] == 0 {
			break
		}
		off, err := tarNumber(field[i : i+12])
		if err != nil {
			return nil, err
		}
		n, err := tarNumber(field[i+12 : i+24])
		if err != nil {
			return nil, err
		}
		out = append(out, tarSparse{off, n})
	}
	return out, nil
}

// readSparseExtensions reads the sparse extension blocks that follow an old GNU
// sparse header, and returns the position after them. Each block holds 21 more
// sparse entries and a flag that says whether another block follows.
func readSparseExtensions(j *job, data []byte, pos int, h *tarHeader) (int, error) {
	for h.extended {
		if err := j.tick(); err != nil {
			return pos, err
		}
		if len(data)-pos < tarBlock {
			return pos, fmt.Errorf("%w: TAR sparse extension runs past the end", ErrMalformed)
		}
		block := data[pos : pos+tarBlock]
		more, err := readSparseMap(block[:504])
		if err != nil {
			return pos, err
		}
		h.sparse = append(h.sparse, more...)
		h.extended = block[504] != 0
		pos += tarBlock
	}
	return pos, nil
}

// expandSparse rebuilds the full content of an old GNU sparse file. The holes
// are zero bytes, as they are on extraction. The full size is charged to the
// decompressed-data limit before it is allocated, and every region must lie
// inside the file in increasing, non-overlapping order.
func expandSparse(j *job, h *tarHeader, body []byte) ([]byte, error) {
	if h.realsize < 0 {
		return nil, fmt.Errorf("%w: TAR sparse real size is negative", ErrMalformed)
	}
	if err := j.addDecompressed(h.realsize); err != nil {
		return nil, err
	}
	out := make([]byte, h.realsize)
	stored := int64(0)
	prevEnd := int64(0)
	for _, s := range h.sparse {
		if s.offset < prevEnd || s.numbytes < 0 || s.offset > h.realsize || s.numbytes > h.realsize-s.offset {
			return nil, fmt.Errorf("%w: TAR sparse map is out of order or out of range", ErrMalformed)
		}
		if stored+s.numbytes > int64(len(body)) {
			return nil, fmt.Errorf("%w: TAR sparse data is shorter than its map", ErrMalformed)
		}
		copy(out[s.offset:s.offset+s.numbytes], body[stored:stored+s.numbytes])
		stored += s.numbytes
		prevEnd = s.offset + s.numbytes
	}
	j.remove(KindStructure, "TAR old GNU sparse file (written as a full-size regular file)", 1)
	return out, nil
}

// paxRecord is one key and value of a PAX extended header.
type paxRecord struct {
	key string
	val []byte
}

// parsePAXRecords reads the "length key=value LF" records of a PAX header. The
// length counts the whole record, including itself.
func parsePAXRecords(body []byte) ([]paxRecord, error) {
	var recs []paxRecord
	p := 0
	for p < len(body) {
		sp := bytes.IndexByte(body[p:], ' ')
		if sp <= 0 {
			return nil, fmt.Errorf("%w: bad PAX record length", ErrMalformed)
		}
		n := 0
		for _, c := range body[p : p+sp] {
			if c < '0' || c > '9' {
				return nil, fmt.Errorf("%w: bad PAX record length", ErrMalformed)
			}
			n = n*10 + int(c-'0')
			if n > len(body) {
				return nil, fmt.Errorf("%w: PAX record runs past the header", ErrMalformed)
			}
		}
		if n < sp+3 || p+n > len(body) || body[p+n-1] != '\n' {
			return nil, fmt.Errorf("%w: bad PAX record", ErrMalformed)
		}
		kv := body[p+sp+1 : p+n-1]
		eq := bytes.IndexByte(kv, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("%w: PAX record without a key", ErrMalformed)
		}
		recs = append(recs, paxRecord{key: string(kv[:eq]), val: kv[eq+1:]})
		p += n
	}
	return recs, nil
}

// isPAXSparseKey reports whether a PAX key belongs to the PAX sparse formats,
// which this package does not rewrite.
func isPAXSparseKey(key string) bool {
	return len(key) >= 11 && key[:11] == "GNU.sparse."
}

// applyPAXRecord keeps the PAX records that name a member (path, linkpath,
// size) and drops every other record, reporting what it dropped. PAX sparse
// records are refused.
func applyPAXRecord(j *job, r paxRecord, pend *tarPending, scope string) error {
	switch {
	case isPAXSparseKey(r.key):
		return fmt.Errorf("%w: PAX sparse TAR files are not supported", ErrUnsupported)
	case r.key == "path":
		if pend.path != nil || pend.longName != nil {
			return fmt.Errorf("%w: TAR entry has two names; readers disagree on which applies", ErrMalformed)
		}
		v := string(r.val)
		pend.path = &v
	case r.key == "linkpath":
		if pend.linkpath != nil || pend.longLink != nil {
			return fmt.Errorf("%w: TAR entry has two link targets", ErrMalformed)
		}
		v := string(r.val)
		pend.linkpath = &v
	case r.key == "size":
		if pend.size != nil {
			return fmt.Errorf("%w: TAR entry has two sizes", ErrMalformed)
		}
		n, err := strconv.ParseInt(string(r.val), 10, 64)
		if err != nil || n < 0 {
			return fmt.Errorf("%w: bad PAX size record", ErrMalformed)
		}
		pend.size = &n
	default:
		j.remove(KindUnknownBlock, "TAR PAX record "+paxRecordClass(r.key)+" ("+scope+")", 1)
	}
	return nil
}

// paxRecordClass names a PAX record without printing its value: the known keys
// by name, and any other key by its vendor prefix.
func paxRecordClass(key string) string {
	switch key {
	case "mtime", "atime", "ctime":
		return key
	case "uid", "gid", "uname", "gname":
		return key
	case "comment", "charset", "hdrcharset":
		return key
	}
	for i := 0; i < len(key); i++ {
		if key[i] == '.' {
			return key[:i] + ".*"
		}
	}
	return "other"
}

// safeTARName refuses names that would escape the directory they are extracted
// to: absolute paths, drive letters, backslashes, and any ".." part.
func safeTARName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: TAR entry has an empty name", ErrMalformed)
	}
	if name[0] == '/' || (len(name) >= 2 && name[1] == ':') || strings.ContainsRune(name, '\\') {
		return fmt.Errorf("%w: TAR entry name is absolute or uses a drive or backslash", ErrMalformed)
	}
	for _, part := range bytes.Split([]byte(name), []byte("/")) {
		if string(part) == ".." {
			return fmt.Errorf("%w: TAR entry name leaves the archive", ErrMalformed)
		}
	}
	return nil
}

// safeTARLinkName refuses link targets that are absolute or that can leave the
// archive. A relative target is checked against its link in tarLinksStay.
func safeTARLinkName(link string) error {
	if link == "" || link[0] == '/' || strings.ContainsRune(link, '\\') {
		return fmt.Errorf("%w: TAR link target is empty, absolute or uses a backslash", ErrMalformed)
	}
	return nil
}
