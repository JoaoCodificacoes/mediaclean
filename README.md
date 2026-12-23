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
720, `clipMaxDuration` 20 s. `defaultOptions` exports them.

A video that is already H.264 with AAC or no audio, within the limits, is sent
unchanged. Otherwise it is converted to H.264 MP4 with the short side at most
720 and never enlarged. A clip longer than the duration limit is refused, not
trimmed. A clip whose sound cannot be kept, or that this browser cannot decode
or encode, is refused as `bad_clip`.

**Browser limits.** The conversion uses WebCodecs, so it is limited to what the
browser can encode. Only H.264 video and AAC audio are produced. AAC audio is not
encoded in every browser: if it is missing, a clip with other audio is refused.
No WebAssembly AAC encoder is included, so the package works under a Content
Security Policy that forbids WebAssembly.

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

Supported since v0.2.0: JPEG (including MPO, first picture only), PNG, GIF, WebP, BMP, PNM
(P2 to P7), SVG and SVGZ, MP4, MOV, M4A, M4V, M4B, 3GP, 3G2, F4V, WAV, AIFF and AIFC
(listed compression types), FLAC, MP3.

Supported since v0.3.0: plain ZIP archives. Members of a supported type are cleaned; other members
(including a Word or PDF file inside the archive) are kept as they are and listed under Kept, so
check the report. ZIP64, encrypted, multi-disk and damaged archives are refused.

Not supported: raw ADTS AAC, RAR, Office, OpenDocument, EPUB, PDF, HEIF, AVIF, Matroska, camera
RAW. Each refusal returns a typed error; nothing is passed through unchecked.

What was tested, what was refused and the known limits: `docs/results/`.
Proof procedure: `.claude/skills/verify-mediaclean/SKILL.md`.
