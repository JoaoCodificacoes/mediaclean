# archives-text family results

Branch `family/archives-text`. Families are committed one at a time, each when complete.
Done: torrent. Not yet: TAR and gzip headers, XML/XSD/XSL and CSS, XPS/OXPS, ZIP64 and
bytes before the first ZIP signature (see "Not done" at the end).

## Torrent (.torrent, BEP 3 v1, BEP 52 v2 and hybrid)

### What is removed, kept and refused

| Item | Result | Why |
|---|---|---|
| `creation date` | removed (KindDates) | identifies when the torrent was made |
| `created by` | removed (KindSoftware) | client name and version |
| `comment`, `comment.utf-8` | removed (KindComment) | free text |
| `publisher`, `publisher.utf-8`, `publisher-url`, `publisher-url.utf-8` | removed (KindAuthor) | identifies the publisher |
| `encoding` | removed when every name in info is UTF-8 (not needed); kept with a finding otherwise | the names are raw bytes and are not re-encoded |
| unknown top-level keys | removed (KindUnknownBlock), key name not printed | not a BEP key |
| bytes after the top-level dictionary | removed (KindTrailing) | nothing after the dictionary is part of the torrent |
| `info` | kept byte for byte (KindStructure) | the info-hash is the SHA-1 of these bytes; changing one byte changes the torrent's identity |
| `source` inside info | kept, listed (KindProvenance) | it is inside info, so removing it would change the info-hash |
| other keys inside info, per-file `mtime` | kept, listed | same reason |
| `announce`, `announce-list`, `url-list`, `httpseeds` | kept, URLs scrubbed (see below) | the torrent does not work without trackers and web seeds |
| `nodes` | kept, listed | DHT bootstrap addresses; a trackerless torrent needs them |
| `piece layers` (BEP 52) | kept byte for byte, listed | v2 hashes; removing them breaks v2 |

Refused (typed error, never passed on): dictionary keys not strictly sorted or repeated, integers
with a leading zero or `-0`, string lengths with a leading zero, a string or container that runs
past the end, an unterminated value, a top level that is not a dictionary, a missing `info`
dictionary, an info dictionary without `name` or `piece length`, nesting deeper than
`Options.MaxDepth`, more values than `Options.MaxEntries`.

### Passkeys and logins in tracker URLs (decision)

A tracker URL can carry a passkey that identifies the person who downloaded the torrent. The
cleaner keeps the URL (the torrent needs it) and removes:
- `user:password@` in the host part (KindProvenance, "URL passkey or login");
- query parameters named `passkey`, `pass`, `password`, `pwd`, `key`, `authkey`, `auth`,
  `token`, `secret`, `uid`, `user`, `username`, `session` (case-insensitive).
Everything else in the URL is unchanged, and a fragment is kept. Each removal is reported.
**Limit:** a passkey written into the path (for example `/announce/<passkey>`) is not known to
be a passkey, so it is kept and the URL's path is kept. The gate and the tests check the query
and login forms only. If a tracker needs its passkey, the user must add it back.

### Strictness and the info-hash

`cleanTorrent` never re-encodes `info`: it copies the input bytes. The info-hash is therefore
unchanged by construction. A test (`TestTorrentInfoHashUnchanged`) checks that the output has the
`4:info` key directly followed by the input's info bytes, and that their SHA-1 matches.
The top-level dictionary is rebuilt with keys in sorted order, so the output is canonical.

## Gates

- **Independent reader** (`scripts/gates/torrent.py`): a pure-Python bencode reader written from
  the specification, not from the Go code. It checks that the output parses strictly, that no
  denied top-level key remains, that no trailing bytes remain, that no passkey or login is in an
  announce, announce-list or url-list URL, and that the info dictionary bytes and SHA-1 equal the
  input's.
- **libtorrent cross-check** (when the `libtorrent` Python binding is importable): the v1 and v2
  info-hashes of input and output must agree. libtorrent 2.1.3 (PyPI wheel) was used.
- **Self-test** (`python3 -I scripts/gates/torrent.py --selftest`, run by `scripts/verify.sh gates`):
  four bad outputs (creation date left in, passkey left in, info bytes changed, bytes after the
  end) must fail, and a clean torrent must pass.
- **Canary** (unit test `TestTorrentRemovesCanaries`): CANARY7731 is planted in comment,
  comment.utf-8, created by, publisher, publisher-url, publisher.utf-8, a passkey, a login, a
  url-list token, an unknown key and trailing bytes. None of the hidden values survive. The tracker
  host and web seed path are kept by design and are listed under Kept.

## Corpus

| Source | Files | Result |
|---|---|---|
| Debian `bt-cd` netinst torrents, from cdimage.debian.org (real, v1): `debian-13.8.0-amd64-netinst`, `debian-edu-`, `debian-mac-` | 3 | 3 pass; independent reader and libtorrent agree |
| Generated with libtorrent 2.1.3 (v1, v2-only, hybrid), each with a canary in creator, comment, tracker passkey, HTTP seed token and creation date | 3 | 3 pass; libtorrent agrees on the info-hashes |
| archive.org `_archive.torrent` URLs | 12 tried | not torrents (HTML pages returned); not used |

Real files are not committed. They are in a local scratch directory. Sources and hashes are
listed in the table above so that the coordinator can record them in
`docs/corpus-manifest.tsv` (URL: `https://cdimage.debian.org/debian-cd/current/amd64/bt-cd/<name>.torrent`).

**Shortfall:** 3 real torrents, not the 10 the brief asks for. Other producers (Transmission,
qBittorrent, libtorrent test data, mktorrent) could not be fetched from this session. An attempt to
fetch test fixtures from PyPI and npm source packages was refused by the session's permission
policy and was not retried.

## Mutations (torrent entries in `scripts/gates/mutate.py`)

| Change | Caught by |
|---|---|
| info re-encoded instead of copied | TestTorrentIdempotent, TestTorrentInfoHashUnchanged, TestTorrentRemovesCanaries |
| creation date kept | TestTorrentRemovesCanaries |
| comment kept | TestTorrentRemovesCanaries |
| trailing bytes not reported | TestTorrentRemovesCanaries, TestTorrentTrailingBytesRemoved |
| passkey parameter not removed | TestTorrentRemovesCanaries, TestTorrentURLPasskeys |
| URL login not removed | TestTorrentIdempotent, TestTorrentRemovesCanaries, TestTorrentURLPasskeys |
| dictionary key order not checked | TestTorrentRefusesNonCanonical |
| integer leading zero accepted | TestTorrentRefusesNonCanonical |
| encoding key always dropped | TestTorrentEncodingDropped |
| detection accepts any text starting with d | TestTorrentDetect |

All 10 caught. The first run of the info-re-encode mutation was caught only incidentally
(TestTorrentIdempotent); the containment check was then tightened so the key and the bytes must
be adjacent.

## Fuzzing

`FuzzTorrent` (`clean/fuzz_torrent_test.go`): 60 s, `GOMAXPROCS=2`, 612,496 executions, no failure.
Seeds: the canary torrent, a source-tagged torrent, a torrent with trailing bytes, a minimal torrent.

## Known limits (torrent)

- Element text and attribute names inside `info` are content and kept; the cleaner does not
  rename or hash them.
- A passkey in a URL path is not removed (see above).
- Tracker and web seed hosts are kept: they reveal where the content is served.
- Piece hashes and the file layout (names, sizes) are the content of the torrent and are kept.
- Per-file `mtime` and the `source` tag inside `info` are kept because they are part of the
  info-hash.
- Only the Go unit tests, the gate and the fuzz target were run. Other torrent producers were not
  tested.
- Strictness: a torrent whose dictionary keys are not sorted (some old producers) is refused, not
  repaired.
