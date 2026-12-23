package clean

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"strings"
	"testing"
)

// The helpers below write bencode by hand for the test files. Expected values
// come from the bencode rules and from the canary strings, never from the
// cleaner's own parser.

func bStrT(s string) []byte { return []byte(strings.Join([]string{itoaT(len(s)), ":", s}, "")) }

func bIntT(n int) []byte { return []byte("i" + itoaT(n) + "e") }

func itoaT(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// bDictT writes a dictionary from key/value pairs given in the order they must
// appear. The caller sorts them; a test that needs bad order writes raw bytes.
func bDictT(kv ...[]byte) []byte {
	out := []byte{'d'}
	for _, b := range kv {
		out = append(out, b...)
	}
	return append(out, 'e')
}

func kvT(key string, val []byte) []byte { return append(bStrT(key), val...) }

// infoV1 is a single-file v1 info dictionary. source is the optional source tag
// (inside info, kept). The piece hashes are 40 bytes of binary data.
func infoV1(source string) []byte {
	pieces := bytes.Repeat([]byte{0xAB, 0x01}, 20)
	kv := []([]byte){
		kvT("length", bIntT(1234)),
		kvT("name", bStrT("file.iso")),
		kvT("piece length", bIntT(16384)),
		kvT("pieces", bStrT(string(pieces))),
	}
	if source != "" {
		kv = append(kv, kvT("source", bStrT(source)))
	}
	return bDictT(kv...)
}

// torrentCanaryParts builds a v1 torrent that holds CANARY7731 in every place
// a metainfo file can keep hidden data, and returns it with its info bytes.
func torrentCanaryParts() (torrent, info []byte) {
	info = infoV1("")
	torrent = bDictT(
		kvT("announce", bStrT("https://tracker.example/announce?passkey=CANARY7731pk&peer=1")),
		kvT("announce-list", []byte("ll"+string(bStrT("udp://t.example:80/announce"))+"el"+
			string(bStrT("https://CANARY7731:pw@t2.example/announce?auth=CANARY7731a"))+"ee")),
		kvT("comment", bStrT("CANARY7731 comment")),
		kvT("comment.utf-8", bStrT("CANARY7731 comment utf8")),
		kvT("created by", bStrT("CANARY7731 client 1.0")),
		kvT("creation date", bIntT(1700000000)),
		kvT("encoding", bStrT("UTF-8")),
		kvT("info", info),
		kvT("publisher", bStrT("CANARY7731 publisher")),
		kvT("publisher-url", bStrT("https://CANARY7731.example/")),
		kvT("publisher.utf-8", bStrT("CANARY7731 publisher utf8")),
		kvT("url-list", bStrT("https://mirror.example/CANARY7731/file.iso?token=CANARY7731t")),
		kvT("x-private", bStrT("CANARY7731 unknown key")),
	)
	return torrent, info
}

// TestTorrentRemovesCanaries plants CANARY7731 in every hidden place and checks
// it is gone, while the info dictionary is byte for byte the same.
func TestTorrentRemovesCanaries(t *testing.T) {
	torrent, info := torrentCanaryParts()
	withTail := append(append([]byte(nil), torrent...), []byte("CANARY7731 tail")...)
	res := mustClean(t, withTail, Options{})
	if res.Format != FormatTorrent {
		t.Fatalf("format = %s, want TORRENT", res.Format)
	}
	// The tracker host and the web seed path are kept on purpose (they are
	// needed to fetch the content), so only the hidden values are checked.
	for _, leaked := range []string{"CANARY7731pk", "CANARY7731a", "CANARY7731:pw", "CANARY7731t", "CANARY7731.example",
		"CANARY7731 comment", "CANARY7731 client", "CANARY7731 publisher", "CANARY7731 unknown", "CANARY7731 tail"} {
		if bytes.Contains(res.Data, []byte(leaked)) {
			t.Fatalf("hidden text %q survived: %q", leaked, res.Data)
		}
	}
	if !bytes.Contains(res.Data, append(bStrT("info"), info...)) {
		t.Fatal("info dictionary is not byte for byte the same")
	}
	for _, want := range []string{"creation date", "created by", "comment", "publisher", "unknown top-level key", "bytes after the torrent dictionary"} {
		found := false
		for _, f := range res.Report.Removed {
			if strings.Contains(f.Location, want) || string(f.Kind) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("report does not list %q as removed: %+v", want, res.Report.Removed)
		}
	}
	if _, ok := findKind(res.Report.Kept, KindStructure); !ok {
		t.Error("no kept finding for the tracker URLs or the info dictionary")
	}
}

// TestTorrentInfoHashUnchanged checks the info dictionary bytes against the
// SHA-1 of the same bytes in the input: the info-hash must not move.
func TestTorrentInfoHashUnchanged(t *testing.T) {
	torrent, info := torrentCanaryParts()
	res := mustClean(t, torrent, Options{})
	// The key must sit right before the info bytes, so the value is the same
	// dictionary and not a string that happens to contain it.
	keyed := append(bStrT("info"), info...)
	start := bytes.Index(res.Data, keyed)
	if start < 0 {
		t.Fatal("info key and dictionary not found in output")
	}
	if sha1.Sum(res.Data[start+len(keyed)-len(info):start+len(keyed)]) != sha1.Sum(info) {
		t.Fatal("info-hash changed")
	}
}

// TestTorrentSourceKeptAndListed checks the source tag inside info is kept and
// listed under Kept, because it is part of the info-hash.
func TestTorrentSourceKeptAndListed(t *testing.T) {
	torrent := bDictT(kvT("info", infoV1("SOURCE-TAG-ABC")))
	res := mustClean(t, torrent, Options{})
	if !bytes.Contains(res.Data, []byte("SOURCE-TAG-ABC")) {
		t.Fatal("source tag was removed, which changes the info-hash")
	}
	if _, ok := findKind(res.Report.Kept, KindProvenance); !ok {
		t.Fatalf("source not listed under Kept: %+v", res.Report.Kept)
	}
}

// TestTorrentIdempotent checks Clean(Clean(x)) == Clean(x) and that the second
// report removes nothing.
func TestTorrentIdempotent(t *testing.T) {
	torrent, _ := torrentCanaryParts()
	first := mustClean(t, torrent, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("second clean changed the output")
	}
	if len(second.Report.Removed) != 0 {
		t.Fatalf("second clean removed %+v", second.Report.Removed)
	}
}

// TestTorrentV2AndHybridKept checks that v2 (file tree, meta version, piece
// layers) and hybrid torrents keep their structures.
func TestTorrentV2AndHybridKept(t *testing.T) {
	layerHash := bytes.Repeat([]byte{0x5C}, 32)
	piecesRoot := bytes.Repeat([]byte{0x7E}, 32)
	fileNode := bDictT(kvT("", bDictT(kvT("length", bIntT(99)), kvT("pieces root", bStrT(string(piecesRoot))))))
	info := bDictT(
		kvT("file tree", bDictT(kvT("a.bin", fileNode))),
		kvT("meta version", bIntT(2)),
		kvT("name", bStrT("v2")),
		kvT("piece length", bIntT(16384)),
		kvT("pieces", bStrT(string(bytes.Repeat([]byte{0x11}, 20)))),
	)
	layers := bDictT(kvT(string(piecesRoot), bStrT(string(layerHash))))
	torrent := bDictT(
		kvT("announce", bStrT("udp://t.example:6969/announce")),
		kvT("info", info),
		kvT("piece layers", layers),
	)
	res := mustClean(t, torrent, Options{})
	if !bytes.Contains(res.Data, layers) {
		t.Fatal("piece layers changed or removed")
	}
	if !bytes.Contains(res.Data, info) {
		t.Fatal("v2 info dictionary changed")
	}
}

// TestTorrentEncodingDropped checks the encoding key is removed when every name
// is UTF-8, and kept with a finding when a name is not.
func TestTorrentEncodingDropped(t *testing.T) {
	good := bDictT(kvT("encoding", bStrT("UTF-8")), kvT("info", infoV1("")))
	res := mustClean(t, good, Options{})
	if bytes.Contains(res.Data, []byte("encoding")) {
		t.Fatal("encoding kept although every name is UTF-8")
	}
	badInfo := bDictT(
		kvT("length", bIntT(1)),
		kvT("name", bStrT("\xff\xfe-latin1")),
		kvT("piece length", bIntT(16384)),
		kvT("pieces", bStrT(string(bytes.Repeat([]byte{1}, 20)))),
	)
	bad := bDictT(kvT("encoding", bStrT("ISO-8859-1")), kvT("info", badInfo))
	res = mustClean(t, bad, Options{})
	if !bytes.Contains(res.Data, []byte("encoding")) {
		t.Fatal("encoding removed although names are not UTF-8")
	}
	if _, ok := findKind(res.Report.Kept, KindUnknownBlock); !ok {
		t.Fatal("kept encoding not listed")
	}
}

// TestTorrentURLPasskeys checks the passkey, login and fragment handling in
// tracker URLs: sensitive parameters and user:password go, everything else
// stays.
func TestTorrentURLPasskeys(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://t.example/announce?passkey=SECRET", "https://t.example/announce"},
		{"https://t.example/announce?peer=1&passkey=SECRET&x=2", "https://t.example/announce?peer=1&x=2"},
		{"https://user:pw@t.example/announce?auth=S#frag", "https://t.example/announce#frag"},
		{"udp://t.example:80/announce", "udp://t.example:80/announce"},
		{"https://t.example/announce?PassKey=S", "https://t.example/announce"},
	}
	for _, c := range cases {
		torrent := bDictT(kvT("announce", bStrT(c.in)), kvT("info", infoV1("")))
		res := mustClean(t, torrent, Options{})
		if !bytes.Contains(res.Data, bStrT(c.want)) {
			t.Errorf("URL %q: want %q in output %q", c.in, c.want, res.Data)
		}
	}
}

// TestTorrentRefusesNonCanonical checks each way the bencode can be damaged or
// non-canonical: the cleaner refuses, and never passes the bytes on.
func TestTorrentRefusesNonCanonical(t *testing.T) {
	okInfo := infoV1("")
	// minimal info: name "x", piece length 1, pieces "" (all canonical)
	const info = "d4:name1:x12:piece lengthi1e6:pieces0:e"
	cases := map[string][]byte{
		"unsorted keys":     []byte("d4:infod4:name1:x12:piece lengthi1e6:pieces0:e8:announce1:xe"),
		"duplicate key":     []byte("d4:info" + info + "4:info" + info + "e"),
		"leading zero int":  []byte("d4:infod4:name1:x12:piece lengthi01e6:pieces0:ee"),
		"negative zero":     []byte("d4:infod4:name1:x12:piece lengthi-0e6:pieces0:ee"),
		"leading zero len":  []byte("d4:infod04:name1:x12:piece lengthi1e6:pieces0:ee"),
		"truncated":         okInfo[:len(okInfo)-3],
		"not a dict":        []byte("li1ee"),
		"no info":           bDictT(kvT("announce", bStrT("x"))),
		"info not a dict":   bDictT(kvT("info", bIntT(3))),
		"info without name": bDictT(kvT("info", bDictT(kvT("piece length", bIntT(1))))),
		"non-string key":    []byte("di1ei2ee"),
		"unterminated":      []byte("d4:info" + info + "e"[:0]),
	}
	for name, data := range cases {
		if _, err := Clean(context.Background(), data, Options{}); err == nil {
			t.Errorf("%s: accepted", name)
		} else if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: untyped error %v", name, err)
		}
	}
}

// TestTorrentDepthBomb checks a deeply nested list is refused by the depth
// limit, without recursion that grows with the input.
func TestTorrentDepthBomb(t *testing.T) {
	deep := []byte("d4:info" + strings.Repeat("l", 100000))
	_, err := Clean(context.Background(), deep, Options{})
	if !errors.Is(err, ErrLimit) && !errors.Is(err, ErrMalformed) {
		t.Fatalf("deep nesting: %v", err)
	}
}

// TestTorrentDetect checks the signature: a torrent is recognised, and other
// data that starts with d, or that mentions info, is not.
func TestTorrentDetect(t *testing.T) {
	torrent, _ := torrentCanaryParts()
	if !detectTorrent(torrent) {
		t.Fatal("torrent not detected")
	}
	for name, data := range map[string][]byte{
		"plain text":  []byte("dog food and 4:info in a note"),
		"svg":         []byte(`<svg xmlns="http://www.w3.org/2000/svg"><!-- 4:info --></svg>`),
		"xml":         []byte(`<?xml version="1.0"?><doc>4:info</doc>`),
		"no info key": bDictT(kvT("announce", bStrT("x"))),
	} {
		if detectTorrent(data) {
			t.Errorf("%s detected as torrent", name)
		}
	}
}

// TestTorrentTrailingBytesRemoved checks bytes after the dictionary are removed
// and reported, and the torrent still cleans.
func TestTorrentTrailingBytesRemoved(t *testing.T) {
	torrent := append(bDictT(kvT("info", infoV1(""))), []byte("\x00\x00 trailing")...)
	res := mustClean(t, torrent, Options{})
	if bytes.Contains(res.Data, []byte("trailing")) {
		t.Fatal("trailing bytes kept")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); !ok {
		t.Fatal("trailing bytes not reported")
	}
}
