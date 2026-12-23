package clean

import (
	"bytes"
	"fmt"
	"sort"
	"unicode/utf8"
)

// cleanTorrent rewrites a BitTorrent metainfo file (.torrent, BEP 3, BEP 52).
//
// The info dictionary is copied byte for byte, because the info-hash is the
// SHA-1 of its bytes and changing one byte changes the torrent's identity. That
// includes the source tag, which is inside info and is listed under Kept. Piece
// layers (BEP 52) and the other top-level keys a client needs are kept as they
// are. Creation date, creator, comment, publisher, unknown top-level keys and
// anything after the top-level dictionary are removed and reported.
//
// Tracker and web seed URLs are kept, because the torrent does not work without
// them. A passkey or login in such a URL (a query parameter named passkey, key,
// auth and similar, or user:password@ in the host part) is removed and reported:
// it identifies the person who downloaded the torrent and is not needed to
// fetch the content from a public tracker.
func cleanTorrent(j *job, data []byte) ([]byte, error) {
	p := &bparser{data: data, j: j}
	root, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if root.kind != bDict {
		return nil, fmt.Errorf("%w: torrent is not a dictionary", ErrMalformed)
	}
	info := root.lookup("info")
	if info == nil || info.kind != bDict {
		return nil, fmt.Errorf("%w: torrent has no info dictionary", ErrMalformed)
	}
	if info.lookup("name") == nil || info.lookup("piece length") == nil {
		return nil, fmt.Errorf("%w: info dictionary lacks name or piece length", ErrMalformed)
	}
	if trailing := len(data) - p.pos; trailing > 0 {
		j.remove(KindTrailing, "bytes after the torrent dictionary", trailing)
	}
	reportTorrentInfo(j, info)

	namesUTF8 := torrentNamesUTF8(info)
	var out bytes.Buffer
	out.WriteByte('d')
	entries := append([]bentry(nil), root.dict...)
	sort.SliceStable(entries, func(a, b int) bool { return bytes.Compare(entries[a].key, entries[b].key) < 0 })
	for _, e := range entries {
		var val []byte
		switch key := string(e.key); key {
		case "info":
			j.keep(KindStructure, "info dictionary (kept byte for byte: the info-hash depends on it)", 1)
			val = e.val.raw
		case "announce", "announce-list", "url-list", "httpseeds":
			val = scrubTorrentURLs(j, key, e.val)
			j.keep(KindStructure, "tracker and web seed URLs (kept: the torrent needs them)", 1)
		case "nodes":
			j.keep(KindStructure, "DHT bootstrap nodes (kept: a trackerless torrent needs them)", 1)
			val = e.val.raw
		case "piece layers":
			j.keep(KindStructure, "piece layers (BEP 52 piece hashes)", 1)
			val = e.val.raw
		case "encoding":
			if namesUTF8 {
				j.remove(KindUnknownBlock, "encoding (not needed: all names are UTF-8)", 1)
				continue
			}
			j.keep(KindUnknownBlock, "encoding (kept: names are not all UTF-8)", 1)
			val = e.val.raw
		case "creation date":
			j.remove(KindDates, "creation date", 1)
			continue
		case "created by":
			j.remove(KindSoftware, "created by (client name)", 1)
			continue
		case "comment", "comment.utf-8":
			j.remove(KindComment, "torrent comment", 1)
			continue
		case "publisher", "publisher.utf-8", "publisher-url", "publisher-url.utf-8":
			j.remove(KindAuthor, "publisher", 1)
			continue
		default:
			j.remove(KindUnknownBlock, "unknown top-level key", 1)
			continue
		}
		out.Write(bencodeString(e.key))
		out.Write(val)
	}
	out.WriteByte('e')
	return out.Bytes(), nil
}

// infoKeysKnown lists the keys BEP 3, BEP 27, BEP 47 and BEP 52 define inside
// the info dictionary. Any other key in info is kept and listed.
var infoKeysKnown = map[string]bool{
	"name": true, "name.utf-8": true, "piece length": true, "pieces": true,
	"length": true, "files": true, "md5sum": true, "private": true,
	"file tree": true, "meta version": true, "source": true,
}

// reportTorrentInfo lists what is kept inside the info dictionary: the source
// tag, keys that are not standard, and per-file times (which cannot be removed
// without changing the info-hash).
func reportTorrentInfo(j *job, info *bval) {
	for _, e := range info.dict {
		key := string(e.key)
		switch {
		case key == "source":
			j.keep(KindProvenance, "info source (inside info: removing it would change the info-hash)", 1)
		case key == "private":
			j.keep(KindStructure, "info private flag", 1)
		case !infoKeysKnown[key]:
			j.keep(KindUnknownBlock, "info key "+key+" (inside info: kept, changing it would change the info-hash)", 1)
		}
	}
	if files := info.lookup("files"); files != nil && files.kind == bList {
		mtimes := 0
		for _, f := range files.list {
			if f.kind == bDict && f.lookup("mtime") != nil {
				mtimes++
			}
		}
		if mtimes > 0 {
			j.keep(KindDates, "per-file mtime inside info (kept: changing it would change the info-hash)", mtimes)
		}
	}
}

// torrentNamesUTF8 reports whether every string in info, except the binary piece
// hashes, is valid UTF-8. Only then is the encoding key not needed.
func torrentNamesUTF8(v *bval) bool {
	ok := true
	var walk func(b bval, key string)
	walk = func(b bval, key string) {
		switch b.kind {
		case bStr:
			if key != "pieces" && key != "pieces root" && !utf8.Valid(b.str) {
				ok = false
			}
		case bList:
			for _, item := range b.list {
				walk(item, "")
			}
		case bDict:
			for _, e := range b.dict {
				if !utf8.Valid(e.key) && string(e.key) != "pieces root" {
					ok = false
				}
				walk(e.val, string(e.key))
			}
		}
	}
	walk(*v, "")
	return ok
}

// scrubTorrentURLs covers the URL keys: the trackers and tiers (announce,
// announce-list), web seeds (BEP 19, url-list) and HTTP seeds (BEP 17,
// httpseeds). It returns the bencoded value with passkeys and logins removed
// from every URL in it. A value without URLs comes back unchanged.
func scrubTorrentURLs(j *job, key string, v bval) []byte {
	removed := 0
	var enc func(b bval) []byte
	enc = func(b bval) []byte {
		switch b.kind {
		case bStr:
			s, n := scrubURL(b.str)
			removed += n
			return bencodeString(s)
		case bList:
			out := []byte{'l'}
			for _, item := range b.list {
				out = append(out, enc(item)...)
			}
			return append(out, 'e')
		}
		return b.raw
	}
	out := enc(v)
	if removed > 0 {
		j.remove(KindProvenance, key+" URL passkey or login", removed)
	}
	return out
}

// sensitiveURLParams are query parameter names that carry a tracker passkey or
// a login. Matching is case-insensitive.
var sensitiveURLParams = map[string]bool{
	"passkey": true, "pass": true, "password": true, "pwd": true, "key": true,
	"authkey": true, "auth": true, "token": true, "secret": true, "uid": true,
	"user": true, "username": true, "session": true,
}

// scrubURL removes the user:password@ part and the sensitive query parameters
// from a URL. It returns the new bytes and how many items it removed. A string
// that is not a URL (no "://") is returned unchanged.
func scrubURL(s []byte) ([]byte, int) {
	at := bytes.Index(s, []byte("://"))
	if at < 0 {
		return s, 0
	}
	removed := 0
	head := s[:at+3]
	rest := s[at+3:]
	// The authority ends at the first '/', '?' or '#'.
	authEnd := len(rest)
	if i := bytes.IndexAny(rest, "/?#"); i >= 0 {
		authEnd = i
	}
	auth := rest[:authEnd]
	if i := bytes.LastIndexByte(auth, '@'); i >= 0 {
		auth = auth[i+1:]
		removed++
	}
	tail := rest[authEnd:]
	fragment := []byte(nil)
	if i := bytes.IndexByte(tail, '#'); i >= 0 {
		fragment = tail[i:]
		tail = tail[:i]
	}
	var query []byte
	path := tail
	if i := bytes.IndexByte(tail, '?'); i >= 0 {
		path = tail[:i]
		query = tail[i+1:]
	}
	var kept [][]byte
	if query != nil {
		for _, param := range bytes.Split(query, []byte("&")) {
			name := param
			if i := bytes.IndexByte(param, '='); i >= 0 {
				name = param[:i]
			}
			if sensitiveURLParams[string(bytes.ToLower(name))] {
				removed++
				continue
			}
			kept = append(kept, param)
		}
	}
	out := make([]byte, 0, len(s))
	out = append(out, head...)
	out = append(out, auth...)
	out = append(out, path...)
	if len(kept) > 0 {
		out = append(out, '?')
		out = append(out, bytes.Join(kept, []byte("&"))...)
	}
	out = append(out, fragment...)
	return out, removed
}

// detectTorrent reports whether data starts with a bencoded dictionary that
// has an info key near the start. The strict parse happens in cleanTorrent,
// which refuses a damaged torrent instead of passing it on.
func detectTorrent(data []byte) bool {
	// A bencoded dictionary starts with d and then the length of its first key.
	if len(data) < 2 || data[0] != 'd' || !isDigit(data[1]) {
		return false
	}
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	return bytes.Contains(head, []byte("4:info"))
}
