# mediaclean

Checks and shrinks user uploads before they are stored: photos, GIFs and short
MP4 clips. Every file is judged by its bytes, not its name or declared type.

It is a library with two parts:

- **Go** (`github.com/JoaoCodificacoes/mediaclean`, package `mediaclean`): runs on
  the server. It rewrites what it accepts and refuses what it cannot check.
- **Browser** (`web/`, npm package `mediaclean`): runs before upload. It shrinks
  photos, passes GIFs through, and converts videos to H.264 MP4 when needed.

The Go package must run even when the browser package is used. The browser
package reduces what is sent; only the server package checks what is stored.

## What it refuses

| Reason | Meaning |
| --- | --- |
| `too_large` | larger than the size cap |
| `bad_type` | the bytes are not the kind the caller declared, or cannot be parsed |
| `too_long` | a clip longer than the duration cap |
| `too_many_pixels` | a photo or clip side or pixel count over its cap, or a decoder that would take too much memory |
| `too_many_frames` | a GIF with more frames than allowed |

## Go

```go
p, err := mediaclean.New(mediaclean.DefaultLimits())
if err != nil {
    return err // a Limits value was out of range; errors.Is(err, mediaclean.ErrInvalidLimits)
}
res, err := p.Process(ctx, mediaclean.KindPhoto, data)
var refused *mediaclean.Error
if errors.As(err, &refused) {
    // refused.Reason is one of the values above
}
```

Change limits by copying `DefaultLimits()` and editing the fields you need:

```go
l := mediaclean.DefaultLimits()
l.PhotoStoredSide = 1024
p, err := mediaclean.New(l)
```

Nothing is transcoded on the server: photos and GIFs are re-encoded, and clips
are rewritten with only the boxes needed to play. Metadata is dropped.

## Limits

| Field | Default | Applies to |
| --- | --- | --- |
| `MaxConcurrent` | 2 | files processed at once |
| `TimeBudget` | 20 s | one file |
| `PhotoBytes` | 5,000,000 | photo size, before parsing |
| `PhotoSide` | 4096 | photo side in the header |
| `PhotoPixels` | 16,777,216 | photo width times height |
| `PhotoDecodeBytes` | 100,000,000 | estimated decoder memory |
| `PhotoStoredSide` | 2048 | longer side of the stored JPEG |
| `PhotoJPEGQuality` | 85 | stored JPEG quality, 1 to 100 |
| `GIFBytes` | 5,000,000 | GIF size, before parsing |
| `GIFFrames` | 300 | frames |
| `GIFScreen` | 1024 | logical screen side |
| `GIFArea` | 50,000,000 | screen pixels summed over frames |
| `GIFDelay` | 10 s | total delay |
| `GIFStoredBytes` | 5,000,000 | re-encoded GIF size |
| `ClipBytes` | 5,000,000 | MP4 size, before parsing |
| `ClipDuration` | 20.5 s | clip length |
| `ClipDim` | 1920 | clip track side |

`PhotoStoredSide` should be at least half of `PhotoSide`. The shrink reads
every source pixel only up to that ratio; above it the output is valid but can
alias. `New` refuses values outside the ranges the code can represent.

## Browser

```ts
import { prepareFile, FileRefused } from 'mediaclean';

try {
  const { type, body } = await prepareFile(file, { signal, onProgress });
  // upload `body` with its own type
} catch (error) {
  if (error instanceof FileRefused) {
    // error.code: 'too_large' | 'bad_photo' | 'bad_clip' | 'too_long'
  }
  throw error;
}
```

Browser limits (all optional; defaults shown): `maxBytes` 5,000,000,
`photoSide` 2048, `photoQuality` 0.85, `clipMaxDimension` 1920, `clipHeight`
720, `clipMaxDuration` 20 s, `clipOverlong` `'refuse'`, `clipAudioFallback`
`'refuse'`. `defaultOptions` exports them.

A video (MP4 or MOV, for example) with H.264 pictures and AAC or no audio, within
the limits, is rewritten as a new MP4 rather than returned as it was. Its packets are copied without re-encoding, and
the container is written again, so the title, dates, camera and GPS tags, extra
tracks and unknown boxes do not reach the caller. Rotation is kept. Other videos
are converted to H.264 MP4 with the short side at most 720 and never enlarged.
A conversion over `maxBytes` is tried again at 70% and then 40% of the bitrate
budget; `too_large` is raised only after the last try.

A clip longer than `clipMaxDuration` is refused as `too_long`. With
`clipOverlong: 'trim'` its first `clipMaxDuration` seconds are kept and converted.
Keep `clipMaxDuration` at or below 20.5 s, the server's limit, which is measured on
every track.

Sound that this browser cannot decode or encode is refused as `bad_clip`. With
`clipAudioFallback: 'drop'` the clip is returned without its sound. A picture that
cannot be decoded or encoded is always refused as `bad_clip`.

**Browser limits.** Conversions use WebCodecs, so they are limited to what the
browser can encode. Only H.264 video and AAC audio are produced. AAC audio is not
encoded in every browser: if it is missing, a clip whose sound must be encoded is
refused, or dropped with `clipAudioFallback: 'drop'`. The rewrite needs no encoder
and runs in any browser. No WebAssembly AAC encoder is included, so the package
works under a Content Security Policy that forbids WebAssembly.

**Licence.** The browser package depends on `mediabunny` 1.66.8, which is
licensed under MPL-2.0. It is loaded only when a file is a video, with a dynamic
`import('mediabunny')`.

## Development

```sh
go test -race ./...                 # Go tests
cd web && npm ci && npm test        # browser unit tests
cd web && npm run build && npm run check:lazy
```

Fixtures under `web/test-fixtures/` are small generated files. Sample media
from real devices is not committed.

## Licence

MIT. See `LICENSE`.

## Clean package

`clean` removes metadata from everyday files and keeps the picture and sound bytes
unchanged. It uses only the standard library.

```go
res, err := clean.Clean(ctx, data, clean.Options{})
// res.Data is the cleaned file; res.Report lists what was removed and kept.
var refused error // errors.Is(err, clean.ErrUnsupported | ErrMalformed | ErrEncrypted | ErrLimit)
```

Command line: `mediaclean [--inspect] [--hidden] [--json] [--include-values] [--drop-color-profile] FILE...`
writes `NAME.cleaned.EXT` next to each input and never overwrites. Exit status: 0 cleaned,
1 usage or file error, 2 refused.

Supported formats. "Removed" and "kept" are the classes of data the cleaner acts on; the result file
named in the last column lists every item, its finding and the evidence. A file that cannot be checked
is refused with a typed error; nothing is passed through unchecked.

| Format (extensions) | Removed | Kept, and why | Refused | Result file |
| --- | --- | --- | --- | --- |
| JPEG, MPO (`.jpg`, `.jpeg`) | Exif, XMP, IPTC and comment segments | picture data; colour profile with device text scrubbed | MPO second picture is dropped and reported, not refused | v0.2.0.md |
| PNG, APNG (`.png`) | text and metadata chunks | picture data; colour profile with device text scrubbed | unknown critical chunks | v0.2.0.md |
| GIF, BMP, WebP, PNM (`.gif`, `.bmp`, `.webp`, `.pnm`, `.ppm`, `.pgm`, `.pbm`) | metadata blocks | picture data | PNM P1 (ASCII bitmap) | v0.2.0.md |
| SVG, SVGZ (`.svg`, `.svgz`) | scripts, editor namespaces, comments, title and description, external references | drawing attributes; fragments; id, class and aria attributes (listed) | — | v0.2.0.md, xml-css.md |
| MP4, MOV, M4V, M4A, M4B, 3GP, 3G2, F4V | identifying text in sample entries; timed GPS and metadata tracks; chapter tracks; SEI encoder text | video and audio packets, unchanged; decoded output identical | QuickTime PCM sound version 1 and 2; undescribed media beyond 64 bytes | v0.2.0.md |
| WAV, AIFF, AIFC, FLAC, MP3 | tags, ID3, APE, Lyrics3 tails, Vorbis comments, pictures, FLAC cue sheet ISRC and catalogue numbers | audio frames, unchanged; AIFC compression types on a list; FLAC speaker layout number, seek table and cue sheet positions | DWVW; FLAC damaged frame; gaps between frames | v0.2.0.md |
| ZIP, ZIP64 (`.zip`) | times, comments, extra fields; members cleaned recursively | member bytes of unknown types, listed under Kept | encrypted, multi-disk, duplicate or unsafe names, bad CRC, extensible ZIP64 records | v0.3.0.md, zip64.md |
| TAR (`.tar`, `.tar.gz`, `.tgz` by content) | user and group names, ids, times, PAX and GNU extras | member data, unchanged; members cleaned as files | character and block devices, FIFOs | archives-text.md |
| gzip (`.gz`, `.gzip`, `.svgz`) | file name, comment, time, platform byte, extra field | the content, cleaned as a file of its own | content of an unknown type; bombs past the size limit; bad trailer | archives-text.md |
| Torrent (`.torrent`) | creation date, creator, comment, publisher, unknown keys | the `info` dictionary byte for byte, so the info-hash does not change | — | archives-text.md |
| JPEG 2000 (`.jp2`, `.j2k`) | XML and XMP boxes, unknown boxes, COM markers | codestream data; tile-part lengths rewritten | JPX (Part 2) files | jpeg2000.md |
| JPEG XL (`.jxl`) | Exif, XMP and other boxes; bytes after the last frame | codestream, unchanged; frames walked to the end | frame or extra-channel names; ICC profile inside the codestream; permuted table of contents | jpegxl.md |
| HEIC, HEIF, AVIF (`.heic`, `.heif`, `.avif`) | Exif and XMP items, thumbnails, depth and matte items, content type strings | the primary picture and the items it needs | image sequences; compact `mini` header; uncompressed items | heif.md |
| AVI (`.avi`) | Exif and comments in frames, MPEG-4 user data | encoder strings where the decoder needs them, listed | RIFF sizes past the end of the file | avi.md |
| WMV, WMA (`.wmv`, `.wma`, `.asf`) | titles, authors, tags, dates, file ID, codec descriptions, padding, MPEG-4 user data | playback values (shape, volume range), the seek index, Windows Media video data (not inspected, listed) | protected (DRM) files | asf.md |
| Matroska, WebM, MKA (`.mkv`, `.webm`, `.mka`) | tags, attachments (except fonts needed by ASS subtitles), Void and CRC elements, unknown elements | packets, unchanged; fonts needed by subtitles, listed | encrypted tracks; laced video; two Segments; Segment past the end of the file | matroska.md |
| Ogg, Vorbis, Opus, Speex, Theora, OGA (`.ogg`, `.oga`, `.ogv`, `.opus`) | comment packets, padding, application and picture blocks | audio and video packets, granules, streams | page checksum wrong; truncated; a non-standard header layout | ogg.md |
| PDF (`.pdf`) | Info, XMP, document ID (rewritten), thumbnails, attachments, JavaScript, unreferenced objects | page content and fonts; colour profiles (an unparseable one is replaced by its `/Alternate` device space) | encrypted files; JPX images; inline images; content filters not on the list | pdf.md |
| TIFF (`.tif`, `.tiff`) | Exif, XMP, IPTC, Photoshop resources, text tags | strips and tiles, unchanged; slack cut only where uncompressed | junk before the header; old-style JPEG compression; RAW markers (DNG, CFA) | tiff-psd.md |
| PSD, PSB (`.psd`, `.psb`) | XMP, IPTC, Exif, thumbnails, URLs, history, file info, resource names | layer structure, pixels, colour profile; smart objects only when the whole structure is checked | descriptor values outside the checked list | tiff-psd.md |
| DNG (`.dng`) | serial number, unique IDs, original file name, dates, ownership names | image structure and the tags a decoder needs | — | raw.md |
| Canon CR2 (`.cr2`) | bytes no live structure uses (zeroed and counted) | Canon structures in place, so offsets stay valid | — | raw.md |
| Sony ARW (`.arw`, twenty camera models listed in raw.md) | serial number, dates, GPS, owner, preview pictures, unknown maker data | sensor data unchanged; the camera model, colour, crop and lens correction values a decoder needs, listed | any other Sony model | raw.md |
| Canon CR3 (`.cr3`) | serial number, owner, artist, copyright, dates, GPS, firmware, XMP, thumbnail; every box, entry and byte not on the keep list | raw picture data, unchanged; the preview without its metadata; exposure, lens and colour settings | camera models that were not tested; more than one picture or an unknown layout | raw.md |
| XML (`.xml`) | metadata vocabularies (XMP, RDF, IPTC, Adobe, Inkscape, Sodipodi), comments | element structure and attributes not in those vocabularies | non-UTF-8 encoding | xml-css.md |
| CSS (`.css`) | comments; `url()` and `@import` that point to local files, home folders or `//host` | rules and declarations; `http` and `https` addresses, listed | malformed rules (dropped and reported) | xml-css.md |
| Word, Excel and PowerPoint (`.docx`, `.docm`, `.dotx`, `.xlsx`, `.xlsm`, `.xltx`, `.pptx`, `.pptm`, `.ppsx`, `.potx`) | author, revision and edit history; creation and revision identifiers; core, app and custom document properties; external links to local files; custom XML and XML mappings; printer and web publishing settings; the protection password hash | text, formulas, styles, charts and pictures; macros and hidden content, kept and listed by default (`RemoveHiddenContent` removes them) | damaged EMF or WMF pictures and WMF escape records; OLE objects; data connections and query tables; linked pictures to external local files; XML DOCTYPE and entities | ooxml.md |
| OpenDocument (`.odt`, `.ods`, `.odp`, `.odg`, `.ott`, `.ots`, `.otp`, `.otg`) | document metadata, saved view and printer settings, thumbnails, annotations, names the schema does not define; remote pictures, links and form targets that load on open; scripts and macros with `RemoveHiddenContent` | content and styles, pictures, hyperlinks (listed) | encrypted packages; other OpenDocument types (chart, formula, database, master document, web page); hidden sheets, slides and text that `RemoveHiddenContent` cannot remove | odf-epub.md |
| EPUB 2 and 3 (`.epub`) | package metadata not needed by a reader, collection data, bindings with no element, comments; remote images, scripts, forms and style references, and remote `url()` and `@import` in its CSS; remote `base` and meta refresh; identifiers renamed | spine, reading order and links to elements, pictures, fonts, local CSS | PLS, TTML and Adobe page-template documents (namespaces not reviewed); documents that do not parse; encrypted files | odf-epub.md |

Refused, not cleaned: XPS and OXPS (`.xps`, `.oxps`); iWork packages (`.pages`, `.numbers`, `.key`), because
their authors and history sit in `.iwa` data this version does not parse; raw ADTS AAC; the audio formats APE,
WavPack, Musepack, OptimFROG and TAK; and raw photos from other makers and camera models, such as Panasonic RW2,
Nikon NEF, Olympus ORF, Pentax PEF, Samsung SRW and Fujifilm RAF (see raw.md). Each of these returns a typed error.

Not supported: RAR, and any format not in the table above. The cleaner refuses such a file with a typed error.

The compressed picture data of a JPEG, PNG or WebP is copied, not decoded. Bytes that somebody hid inside
it on purpose stay, and the report says so. No camera or editor we tested writes such bytes. To rule them
out for uploads you do not trust, redraw the picture: the upload processor at the root of this module does.

What was tested, what was refused and the known limits: `docs/results/`.
Proof procedure: `.claude/skills/verify-mediaclean/SKILL.md`.
