package clean

import (
	"bytes"
	"fmt"
	"path"
	"strings"
)

// cleanTAR rewrites a TAR archive (v7, ustar, GNU, PAX and old GNU sparse
// headers). Owner ids and names, times, device numbers and PAX records other
// than path, linkpath and size are removed and reported. Headers, block padding
// and the blocking factor are rewritten with fixed values, and the bytes after
// the end-of-archive blocks are dropped. Regular file members of a known format
// are cleaned as files of their own; other members are kept and listed under
// Kept. Hard and symbolic links are kept; a member that would be written through
// a symbolic link, a link that leaves the archive, a traversing or absolute
// name, or two entries with one name and different content refuse the archive.
func cleanTAR(j *job, data []byte) ([]byte, error) {
	entries, err := parseTAR(j, data)
	if err != nil {
		return nil, err
	}
	if err := checkTAREntries(entries); err != nil {
		return nil, err
	}
	links := 0
	for i := range entries {
		e := &entries[i]
		switch e.typ {
		case '1', '2':
			links++
			continue
		case '0':
		default:
			continue
		}
		out, cleaned, err := cleanMember(j, "TAR member", e.name, e.data)
		if err != nil {
			return nil, err
		}
		if cleaned {
			e.data = out
		}
	}
	if links > 0 {
		j.keep(KindStructure, "TAR hard and symbolic links (targets checked to stay inside the archive)", links)
	}
	out, err := writeTAR(entries)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(out, data) {
		j.remove(KindPadding, "TAR header and block padding (rewritten)", 1)
	}
	return out, nil
}

// checkTAREntries applies the checks that need the whole archive: names that
// repeat, hard links whose target is not an earlier regular member, symbolic
// links that leave the archive, and members written through a symbolic link.
func checkTAREntries(entries []tarEntry) error {
	type first struct {
		idx  int
		typ  byte
		data []byte
	}
	seen := map[string]first{}
	symlinks := map[string]bool{}
	for i, e := range entries {
		key := path.Clean(e.name)
		for dir := path.Dir(key); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if symlinks[dir] {
				return fmt.Errorf("%w: TAR member %q is written through a symbolic link", ErrMalformed, e.name)
			}
		}
		if prev, ok := seen[key]; ok {
			if prev.typ != e.typ || !bytes.Equal(prev.data, e.data) {
				return fmt.Errorf("%w: TAR entries named %q disagree", ErrMalformed, e.name)
			}
		} else {
			seen[key] = first{idx: i, typ: e.typ, data: e.data}
		}
		switch e.typ {
		case '1':
			target, ok := seen[path.Clean(e.linkname)]
			if !ok || target.typ != '0' || target.idx >= i {
				return fmt.Errorf("%w: TAR hard link %q has no earlier regular member as target", ErrMalformed, e.name)
			}
		case '2':
			if escapesArchive(path.Join(path.Dir(key), e.linkname)) {
				return fmt.Errorf("%w: TAR symbolic link %q leaves the archive", ErrMalformed, e.name)
			}
			symlinks[key] = true
		}
	}
	return nil
}

// escapesArchive reports whether a cleaned path goes above the archive root.
func escapesArchive(p string) bool {
	return p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/")
}

// detectTAR reports whether data starts with a TAR header block: its checksum
// is right, and it has the ustar or GNU magic, or it is a v7 header with a name
// and a known type flag. The whole archive is checked by cleanTAR.
func detectTAR(data []byte) bool {
	if len(data) < tarBlock || isZeroBlock(data[:tarBlock]) {
		return false
	}
	block := data[:tarBlock]
	if bytes.Equal(block[257:265], []byte("ustar\x0000")) || bytes.Equal(block[257:265], []byte("ustar  \x00")) {
		return true // a damaged checksum is then refused by cleanTAR, not passed on
	}
	h, err := readTARHeader(block)
	if err != nil {
		return false
	}
	return h.name != "" && strings.IndexByte("01234567xgLKSV", h.typ) >= 0
}
