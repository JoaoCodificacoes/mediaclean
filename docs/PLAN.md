# Cleaner plan: v0.2 to v0.8

Goal: `Clean(file)` removes hidden data from every file type the paid cleaners cover, keeps the
content intact, says what it removed, and refuses what it cannot clean fully.

## API (package `clean`, directory `clean/`)

A subpackage, so users of the root upload processor do not compile every format.

- `Clean(ctx, data []byte, Options) (Result, error)` and `Inspect(ctx, data, Options) (Report, error)`.
- `Result{Data, Format, Report}`. `Report` lists `Removed` and `Kept` findings:
  `{Kind, Location, Count}`. `Kind` is a stable value (gps, device, author, dates, software,
  comment, thumbnail, history, tags, provenance, attachment, script, unknown_block, ...).
  Values themselves are only included when `Options.IncludeValues` is set: they are private data.
- `Kept` names everything left on purpose (colour profile, orientation, maker notes in RAW).
  Nothing is ever left behind silently.
- `Options`: limits (input bytes, decompressed bytes, entries, nesting depth, pixels) with safe
  defaults; `KeepColorProfile` (default true); `RemoveHiddenContent` (default false): comments,
  notes, tracked changes, hidden sheets/slides/text, because removing them changes the document.
  When it is false and such content exists, the report lists it under `Kept`.
- Typed errors: unsupported, malformed, encrypted, limit exceeded.
- `cmd/mediaclean`: `mediaclean [--inspect] [--hidden] [--json] FILE...`. Writes
  `name.cleaned.ext`, never overwrites anything.

## Rules for every format

1. Detect by content, never by name.
2. **Allow-list**: keep known-needed structures, drop the rest. Unparseable input is refused.
3. Lossless: never re-encode pixels, audio or video.
4. Drop data after the end of the file and in gaps between structures.
5. Every size/count from the file is checked before allocating. No panics, no unbounded recursion.
6. Clean embedded files too (images in Office/PDF/EPUB, cover art kept only if it is cleaned).
7. If orientation lives only in metadata, keep a minimal rebuilt orientation tag.
8. Signed files: removing data breaks signatures. Remove the signature and report it.
9. Deterministic: same input, same output. Cleaning twice changes nothing.

## Versions

### v0.2: everyday media, CLI
Status: done. Result: docs/results/v0.2.0.md. Later changes are in the README table.

JPEG (incl. MPO and trailing motion-photo video), PNG/APNG, GIF, WebP, BMP, PPM family, SVG/SVGZ
(also scripts, editor namespaces, comments), MP4, M4V, MOV, M4A, M4B, 3GP, F4V (any codec,
fragmented files too, timed-metadata/GPS tracks dropped), MP3 (ID3v1/v2, APE, Lyrics3), AAC/ADTS,
WAV/BWF, AIFF, FLAC. Video/audio stream bytes are copied; encoder text in H.264/H.265 SEI
messages is reported as Kept unless it can be removed safely.

### v0.3: ZIP
Status: done for plain ZIP (docs/results/v0.3.0.md); ZIP64 read and write added later (docs/results/zip64.md). Document packages are refused.

Plain ZIP archives (timestamps, comments, extra fields, contents cleaned recursively). Documents
that are ZIP packages (Office, OpenDocument, EPUB, iWork) are refused until their own version.

### v0.4: Office and other documents
Status: partly done. Done: TAR, gzip, torrent, XML and CSS (docs/results/archives-text.md, xml-css.md); XPS and OXPS refused (xps.md). Not done: bz2 and xz; Office, OpenDocument and EPUB (in progress, refused until then); iWork refused.

Moved out of v0.3 by the owner. TAR and tar.gz/bz2/xz
(owner names, ids, times), DOCX/DOCM, XLSX/XLSM, PPTX/PPTM/PPSX, ODT/ODS/ODP/ODG, XPS/OXPS, EPUB,
XML/XSD/XSL and CSS comments, torrent (creator, date, comment; the info dictionary stays
byte-identical so the info-hash does not change).
Office: docProps, custom XML, people, rsid attributes, printer settings, thumbnails, author
attributes, absolute paths, external template links; relationships and content types stay
consistent. Macros are kept unless RemoveHiddenContent, and reported.
Tracked changes: accept them (drop `w:del`, unwrap `w:ins`), including moves and property changes.

### v0.5: PDF
Status: done for the listed cases (docs/results/pdf.md). Encrypted, JPX and inline-image files are refused. Open items: see the Not done section of pdf.md.

Always a complete rewrite with only reachable objects; never an incremental update. Remove Info,
all XMP streams, document ID (replace with a content-derived one), PieceInfo, page thumbnails,
LastModified, attachments, JavaScript and automatic actions, old revisions, unreferenced objects,
metadata inside embedded JPEG/JPEG 2000 images and embedded fonts' private blocks where safe.
Annotations/comments, form data and hidden layers follow RemoveHiddenContent. Links stay.
Encrypted files that need a password are refused.
pdfcpu (Apache-2.0) may be used as parser/writer if it passes the gates; otherwise write our own.

### v0.6: newer images, other video and audio
Status: partly done. Done: HEIC, HEIF and AVIF (heif.md); JPEG XL (jpegxl.md); JPEG 2000 JP2 and codestream (jpeg2000.md); TIFF (tiff-psd.md); WebM and Matroska (matroska.md); AVI (avi.md); Ogg (ogg.md). In progress: WMV and WMA (ASF), APE, WavPack, Musepack, OptimFROG, TAK.

HEIC/HEIF, AVIF (`iloc` offsets rewritten, Exif/XMP items really removed, not just unlinked), JPEG XL,
JPEG 2000, TIFF, WebM/MKV, AVI, WMV/WMA (ASF), OGG/Opus/Speex/OGA, APE, WavPack, Musepack,
OptimFROG, TAK.

### v0.7: camera RAW and Apple documents
Status: partly done. Done: DNG and CR2 (raw.md). Refused: NEF, ARW, RW2, CR3 (raw.md). In progress: ORF, PEF, SRW, RAF. iWork (Pages, Numbers, Keynote) is refused: see the README.

DNG, CR2, CR3, NEF, ARW, ORF, RW2, PEF, SRW, RAF: remove GPS, owner, serial numbers, dates, XMP,
IPTC, and the same data inside embedded previews, without touching sensor data or the tags needed
to develop it. Maker notes: remove what is known safe, list the rest under Kept.
Pages, Numbers, Keynote: remove previews, document identifiers, metadata plists, authors in `.iwa`.
A type that cannot pass the gates is left unsupported and documented, not shipped half-working.

### v0.8: PSD and a Java package (planned, not started)
Status: PSD and PSB done (docs/results/tiff-psd.md). The Java package has results in docs/results/java.md and is waiting for the owner's decision.

- **PSD and PSB** in the `clean` package. Allow-list the image resources: remove XMP, IPTC, Exif,
  thumbnails, captions, URLs, file info and history, print and slice names. Keep what displays the
  picture (resolution, the ICC profile under the same colour-profile rules, transparency and layer
  structure) and list it under Kept. Layer names and text layers are content that can hold private
  text: keep and report by default, and handle them under RemoveHiddenContent where that can be done
  without changing the picture. Embedded smart objects are files of their own: clean them recursively
  or refuse. Same gates as every other format; merged-image pixels must be identical in an
  independent decoder.
- **Java package** (`java/`), so JVM applications can call the cleaner in-process. Preferred design:
  compile the Go code to WebAssembly (`GOOS=wasip1 GOARCH=wasm`) and run it in a pure-Java
  WebAssembly runtime, with no native library. Input and output in memory; the module gets no
  filesystem or network access. The API mirrors `Clean` and `Inspect`: options, report, and typed
  exceptions for unsupported, malformed, encrypted and limit.
  Status: see docs/results/java.md. The Java package waits for the owner's decision; this plan does not restate its numbers.
- **Decide on evidence first.** A short spike measures time and peak memory against the native CLI
  on a photo, a 5 MB clip and a large file, and checks concurrent calls, a timeout and a hostile
  file (one bad file must not break the next call). Record the numbers in `docs/results/`. If the
  WebAssembly path is too slow or uses too much memory, ship a small HTTP service with a container
  image and a thin Java client instead, and say why.
- **Gate:** Java output is byte-identical to the CLI output for every corpus file, and the reports
  match.
- Publishing to Maven Central needs the owner's account and signing key. Until then the jar is
  attached to the GitHub Release.

## Testing with real files

`corpus/manifest.json` lists each file: URL, sha256, format, source, licence, expected result.
A script downloads into a git-ignored cache and verifies hashes. **Files are never committed**
(licences, and real people's metadata). Aim: at least 10 real files per common format and 3 per
rare one, from at least two sources and different devices/programs.

Sources, all reachable from the build machine:
- Photos: exiftool.org sample images; test images inside Debian's libimage-exiftool-perl source;
  Wikimedia Commons originals (phones, cameras, GPS); Canon/Nikon/Sony/etc. from raw.pixls.us (CC0).
- Video/audio: samples.ffmpeg.org, fate-suite.ffmpeg.org, Wikimedia Commons, archive.org.
- PDF: irs.gov and other .gov sites, archive.org, arXiv.
- Office: archive.apache.org POI source release (test-data); .gov and archive.org documents;
  files produced here by LibreOffice.
- EPUB: gutenberg.org. Everything mixed: the mat2 source package on PyPI (test data).

Every file goes through every gate that applies:

| Gate | Check |
|---|---|
| Independent reader | `exiftool -a -G1 -u -ee3 -j` on the output shows only an allow-listed set of structural tags per format; `mat2 --show` finds nothing |
| Canary | Plant a unique string in every metadata field the format has; it must appear nowhere in the output, raw or after decompressing every stream |
| Same content | Images: decoded pixels identical in an independent decoder. Audio/video: `ffmpeg -c copy -f framehash` per kept stream identical. Office/PDF: page count, text and rendered pages identical (when RemoveHiddenContent is off) |
| Still opens | qpdf --check, LibreOffice, ffmpeg, flac -t, epubcheck, libheif, djxl, LibRaw as fits |
| Recovery | PDF: no earlier revision or orphan object. ZIP: no data between entries. Images: nothing after the end |
| Idempotent | Clean(Clean(x)) == Clean(x), and the second report has nothing Removed |
| Hostile | Truncated at many lengths, random byte flips, decompression bombs, lying sizes, deep nesting: refusal, never a panic, bounded memory and time |
| Fuzz | One target per parser, seeded from generated files, 60 s each before a release |
| Comparison | Anything exiftool or mat2 removes that we keep must be in Kept with a reason |

A test's oracle is never our own parser. A bug found by a real file gets a small generated
regression test, so the normal `go test` needs no network.

## Release gate

A version is tagged only when every gate passes for every format it claims, and
`docs/results/vX.Y.md` records per format: files tested, sources, passes, refusals with reasons,
known limits. A format that fails is moved out of the release and the supported list, in writing.

## Proof standard (Lauren Tan's pstack skills, MIT)

Source: the `pstack/skills/` directory of cursor/plugins at commit 48669ee. Applied here as:

1. **create-verification-skill** -> commit `.claude/skills/verify-mediaclean/SKILL.md` (Launch, Doctor,
   Drive, Evidence, Cleanup, Helpers) plus `features/`, one file per format family. It drives the
   real CLI on real files. One command per level: `scripts/verify.sh quick` (no network) and
   `scripts/verify.sh corpus [format]`. Follow it from a clean clone once per release.
2. **Every gate must be seen failing.** `scripts/verify.sh gates` feeds each gate a deliberately bad
   output (metadata left in, one changed pixel or sample, bytes after the end, a dropped page, an
   older PDF revision) and fails unless the gate goes red. It runs in CI and before every tag.
3. **Break the code too.** Per format, disable one real removal or bounds check on a scratch copy and
   confirm the tests catch it. Record which change and which test. A survivor means a missing test.
4. **create-formal-verification-skill** -> one target, where a mistake silently corrupts or leaks:
   the MP4/HEIF rewrite of chunk offsets (every kept sample keeps its bytes; every output byte is
   either built by us or belongs to a kept sample). Use a verifier that runs on Go code if a
   practical one exists. Otherwise say so plainly and check the real code exhaustively over all small
   layouts plus generated larger ones. State the bounds, and never call a bounded check a proof
   for every file.
5. **tdd** -> a bug found by a real file starts as a small failing generated test, then the fix.
6. **principle-test-behavior-not-implementation** -> test through `Clean`, `Inspect` and the CLI;
   expected values never come from our own parser.
7. **principle-fix-root-causes / attack-the-premise** -> fix the pattern across formats; after two
   failed fixes on one gate, write down and test the shared assumption before a third.
8. **show-me-your-work** -> append-only `docs/decisions.tsv` (ts, phase, decision, why, evidence,
   result). Evidence is a commit, file:line or results file, never a sentence. Before each tag check
   that every row's evidence exists.
9. **interrogate** -> after the last version an independent reviewer who did not write the code tries
   to break it; only findings reproduced by a command count.
