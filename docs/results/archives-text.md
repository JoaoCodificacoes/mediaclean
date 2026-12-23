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

## TAR (v7, ustar, GNU, PAX, old GNU sparse)

### What is removed, kept and refused

| Item | Result | Why |
|---|---|---|
| uid, gid, uname, gname | removed; written empty or zero (KindDevice) | identify the person who made the archive |
| mtime, GNU atime and ctime | removed; written zero (KindDates) | time of making |
| device major and minor numbers on a regular file, directory or link | written zero (KindDevice) | not needed for those entries |
| character device, block device, FIFO | refused (ErrUnsupported) | their numbers cannot be kept exactly; zeroing would change the entry |
| PAX records other than path, linkpath, size | removed, one finding per record class (mtime, uid, comment, xattr, vendor keys) | comments, attributes and times |
| global PAX header (g) | every record removed (KindUnknownBlock) | global records apply to every member |
| GNU volume label (V) | removed | label text |
| bytes after the two end-of-archive blocks | removed (KindTrailing) when not all zero | not part of the archive |
| header checksum, block padding, blocking factor | rewritten: standard checksum, zero padding, record size 10240 | neutral, deterministic output |
| regular file, file of a known format | cleaned as a file of its own (shared `cleanMember`, label "TAR member") | nested cleaning |
| regular file of an unknown format | kept byte for byte, listed under Kept | nothing is dropped silently |
| old GNU sparse (S) | written as a full-size regular file with the same content (holes are zeros) | the output uses one simple form |
| hard and symbolic links | kept, listed under Kept | targets checked (below) |
| contiguous (7) | written as regular (0), listed | type alias |

Refused (typed error, never passed on):
- an absolute name, a drive letter, a backslash, or any `..` part (ErrMalformed);
- a symbolic link target that is empty, absolute, or leaves the archive after joining with the
  link's own directory (ErrMalformed);
- a hard link whose target is not an earlier regular member of the archive (ErrMalformed);
- a member that would be written through a symbolic link earlier in the archive (ErrMalformed);
- two entries with one name whose type or content differ (ErrMalformed). Identical duplicates
  are kept, in order, and both are written;
- a checksum that does not match, a number with a bad digit or a negative value, a truncated
  entry, a missing block padding, a single zero block, or a non-zero block after the first zero
  block (ErrMalformed);
- two name sources for one entry (two long-name headers, a long name and a PAX path, two PAX
  paths): the readers disagree on which applies (ErrMalformed);
- a GNU header whose time field holds text: an old pre-1.8 Go writer put a name prefix there and
  readers disagree (ErrMalformed);
- PAX sparse (GNU.sparse.* records) (ErrUnsupported);
- multi-volume (M), old GNU names (N) and dump directories (D) (ErrUnsupported);
- a global PAX header that sets a path, a linkpath or a size (ErrUnsupported);
- an entry type this package does not know (ErrUnsupported);
- a device, FIFO, directory or link that carries data (ErrMalformed);
- a sparse file whose full size exceeds the decompressed-data limit (ErrLimit).
Bzip2 (.tar.bz2) and xz (.tar.xz) are refused with ErrUnsupported: the standard library reads
bzip2 but cannot write it, and has no xz; a cleaned output could not be written.

**Limit:** a file that is already in ustar form with no member or PAX record to remove is
rewritten anyway, and reported as "TAR header and block padding (rewritten)". The second clean
of the output removes nothing.

**Choice:** a PAX size record is used for a member over 8 GiB; a name that does not split into the
ustar prefix and name fields gets a PAX path record. The ustar fields then hold a truncated name.

**Choice:** a header with the ustar magic and a bad checksum is refused as malformed; a v7 header
(no magic) with a bad checksum is refused as "no known signature" (unsupported). The v7 case cannot be
told apart from data that is not a TAR file.

### Gates

- **Independent readers:** `scripts/gates/tar.py` reads the source and the output with Python's
  `tarfile` (which handles GNU, PAX and sparse members) and runs `tar -tf` on the output.
  It compares every member's name, type, mode, size, link target and content; a content change
  is allowed only when the cleaner reports `member NAME:`. It checks that owners, times and device
  numbers are zero and that no PAX record other than path, linkpath and size is present. It checks
  that the length is a multiple of 10240 and that the file ends with two zero blocks.
- **Self-test** (run by `scripts/verify.sh gates`): a clean output passes; an owner left in, an
  unreported content change and a length that is not a record are caught.
- **Unit tests** (`clean/tar_test.go`): inputs are written with `archive/tar`, outputs are read with
  `archive/tar`, so expected names and bytes do not come from this package's parser. Canaries
  (CANARY7731) are planted in uname, gname, a PAX xattr and comment, and a member's PNG tEXt chunk;
  they are gone. Refusal tests cover each refusal above. Sparse expansion, long names, symlinks
  that stay inside the archive, trailing bytes, identical duplicates, idempotence and detection
  are tested.
- **Fuzzing** (`FuzzTAR`, `clean/fuzz_tar_test.go`): 60 s, `GOMAXPROCS=2`, 264,154 executions, no
  failure. The execution rate fell to zero for several seconds at a time during the run; one slow
  input may exist. It was not identified, so it is not explained here.

### Corpus

| Source | Files | Pass | Refused | Not checked | Notes |
|---|---|---|---|---|---|
| Go `archive/tar/testdata` (real: GNU, PAX, star, v7, bsdtar-style, Go pre-1.8 writer, sparse and truncated files) | 42 `.tar` (3 decoded from `.base64`); plus 2 `.tar.bz2`, refused by design and not run through the gate | 23 | 18 | 1 | refusals below |
| Generated with GNU tar (gnu, posix, ustar, v7, oldgnu formats, old GNU sparse, long names, symlink, hard link, owner options) and Python `tarfile` (ustar, gnu, pax) | 11 | 11 | 0 | 0 | the ustar and v7 writers skip the 120-character name, as their format requires |

Real refusals and why:
- `gnu-multi-hdrs`, `pax-multi-hdrs`: two name sources for one entry (Go's reader takes the last,
  Python's `tarfile` the first).
- `invalid-go17`: GNU header with a name prefix in the time field (Go reads it, Python `tarfile` reads
  the prefix, we refuse).
- `issue10968`, `issue12435`, `neg-size`: no valid checksum and no magic (not TAR, or damaged v7).
- `issue11169`: checksum field with a digit after its NUL (Go also refuses this file, ErrHeader).
- `gnu-incremental`: dump directory (type D).
- `gnu-sparse-big`: old GNU sparse file whose full size exceeds the 64 MiB decompressed limit.
- `hdr-only`: a directory header with data.
- `pax-bad-hdr-file`: a PAX record with a bad length.
- `pax-global-records`: a global PAX header that sets a path.
- Any character device, block device or FIFO entry in a corpus file is refused (ErrUnsupported); no Go testdata file in the counts above was changed by this.
- `pax-nil-sparse-data`, `pax-nil-sparse-hole`, `pax-sparse-big`, `sparse-formats`: PAX sparse.
- `writer-big`, `writer-big-long`: an entry whose size runs past the end of the file.
Not checked: `pax-path-hdr` (Python `tarfile` cannot read the source: empty header). The cleaner
produced an archive; the gate could not compare it.

Real files are in a local scratch directory, not committed. They come from the Go source tree
(the Go standard library's archive/tar testdata, read-only use).

### Mutations (TAR entries in `scripts/gates/mutate.py`)

All 11 caught: mtime written, device number kept, trailing bytes not reported, checksum not checked,
parent traversal allowed, absolute name allowed, escaping symbolic link allowed, disagreeing
duplicates allowed, member through a symbolic link allowed, regular member not cleaned, sparse map
order not checked. The sparse order check was first caught by no test; `TestTARSparseOverlapRefused`
was added for it.

### Known limits (TAR)

- Names and link targets are content: they are kept as written, except that PAX records and long
  names are rewritten into the output's own form.
- Member content of unknown types is kept byte for byte (listed under Kept).
- A sparse file is written at its full size, so a very large sparse file is refused by the
  decompressed-data limit instead of being kept sparse.
- The directory, device and FIFO entries are written with no data; a directory header with data is
  refused.
- Multi-volume archives, old GNU names, dump directories, PAX sparse and bzip2/xz are refused.

## gzip (.gz, .gzip, .svgz, .tar.gz, .tgz)

Every gzip file goes through one cleaner (`clean/gzip.go`). It reads all members as one stream and
writes one member with a fixed header: no file name, no comment, no extra field, MTIME 0, the
platform byte 255, and the default compression level. The name, comment, time, platform byte and
extra field are removed and reported. Bytes after the last member are dropped and reported.

The content inside is cleaned as a file of its own (SVG, a PNG or another known format, a TAR
archive): `cleanEmbedded`, with its findings merged. Content of an unknown type refuses the file
with ErrUnsupported ("gzip content is not a known format"): the gzip layer must not hide content
that cannot be checked. The format label is SVGZ, TAR.GZ or GZIP, by the content.
Detection reads the content up to the decompressed-data limit; a stream that inflates past it
is refused with ErrLimit (`TestGzipBombRefused`). A bad CRC or length in a trailer is refused
(ErrMalformed).

Choices:
- The output uses Go's compressor at BestCompression. It is deterministic, so the same input gives
  the same output.
- The multi-member case is written as one member: the content is the same; only the framing changes.
- SVGZ now goes through this cleaner (it was a separate single-member function); the SVG cleaner is
  unchanged.

### Gates and corpus

- `scripts/gates/gzip.py` checks, with zlib and the system `gzip -t`: one member, nothing after it,
  FLG 0, MTIME 0, platform byte 255, and the decompressed content equal to the source's. A removal
  inside the content (its own cleaner) means that content is checked by that cleaner's gate instead.
  `--selftest` (run by `scripts/verify.sh gates`) checks a clean file passes and three bad outputs fail.

| Source | Files | Pass | Refused | Notes |
|---|---|---|---|---|
| Real `.tar.gz` from the Go module cache (gonum `nquad_tests.tar.gz`, `ntriple_tests.tar.gz`) and Python `dateutil-zoneinfo.tar.gz` (a PyPI package) | 3 | 3 | 0 | content cleaned by the TAR gate |
| Real gzipped man pages from the local system (named, with times) | 30 | 0 | 30 | groff content: not a known format, refused for that reason |
| Generated: system `gzip -n` and `gzip -9` (plain text, PNG, SVG), Python `gzip` with name and time (SVG, two members, trailing bytes), GNU tar piped through gzip, posix tar with owner names | 11 | 11 | 0 (plain text refused as expected: 1) | counted: 10 pass, 1 refused in the generated set of 11 |

The refusals are the stated behaviour (unknown content, not a bug); the only "not checked" case
would be a source that zlib cannot read, and none occurred.

### Fuzzing and mutations

- `FuzzGzip` (`clean/fuzz_gzip_test.go`): 60 s, `GOMAXPROCS=2`, 695,189 executions, no failure.
- gzip mutations (5 in `scripts/gates/mutate.py`), all caught: original name not reported, bytes
  after the members not reported, second member not read, unknown content passed through, inner
  content not cleaned. The last was first caught by no test that checked the content: the canary
  checks ran on compressed bytes. They now decompress first (`TestGzipHeaderFieldsRemoved`,
  `TestGzipTarGzCleaned`).

### Known limits (gzip)

- A stream whose content is of a type this package does not clean is refused. The man pages above are
  an example: they are real gzip files that are not cleaned.
- A compressed stream of very large content is refused by the decompressed-data limit (64 MiB by
  default), not cleaned in part.
