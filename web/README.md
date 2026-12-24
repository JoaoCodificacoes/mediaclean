# mediaclean (browser)

Checks and shrinks photos, GIFs and short video clips in the browser before
upload. Go server package: see the repository README.

```ts
import { prepareFile, FileRefused } from 'mediaclean';

const { type, body } = await prepareFile(file, { signal, onProgress });
```

**This package does not remove metadata from GIFs. Videos are rewritten without their container metadata,
but the packets are copied unchanged, so encoder notes inside the picture data (H.264 SEI messages) stay.
Always run the Go package on the server before you store or show an upload.**

- Photos are redrawn as JPEG, which shrinks them and drops metadata.
- GIFs pass through unchanged, with their metadata.
- A video (MP4 or MOV) with H.264 and AAC or no audio, within the limits, is rewritten as MP4:
  its packets are copied without re-encoding and the container is written again.
  Titles, dates, camera and location tags, extra tracks and unknown boxes are not
  carried over, and rotation is kept. The rewrite does not need an encoder.
- Other videos (MP4, MOV, WebM) are converted to H.264 MP4 with the short side at
  most 720, never enlarged, metadata removed, and rotation baked in.
- A conversion over `maxBytes` is tried again at 70% and then 40% of the byte
  budget, each try a fresh conversion. `too_large` is thrown after the last try.
- A clip longer than `clipMaxDuration` is refused as `too_long`, unless
  `clipOverlong` is `'trim'`, which keeps its first `clipMaxDuration` seconds.

Errors: `FileRefused` with `code` `too_large`, `bad_photo`, `bad_clip` or
`too_long`. A bad option throws `RangeError`. Cancellation rejects with the
signal's reason, also during a retry.

`onProgress` gets values from 0 to 1 while a clip is rewritten or converted. A
retry starts again from 0, so the value can drop back once per retry. It is not
called for photos or GIFs.

## Limits

Defaults: `maxBytes` 5,000,000; `photoSide` 2048; `photoQuality` 0.85;
`clipMaxDimension` 1920 (long side); `clipHeight` 720 (short side);
`clipMaxDuration` 20 seconds; `clipOverlong` `'refuse'` (or `'trim'`);
`clipAudioFallback` `'refuse'` (or `'drop'`). See `defaultOptions`.

`clipAudioFallback: 'drop'` returns the clip without sound when this browser cannot
decode or encode it. A picture that cannot be decoded or encoded is refused as
`bad_clip` whatever the option. Keep `clipMaxDuration` at or below 20.5 seconds,
the server's limit, measured on every track.

## Browser requirements and limits

- Conversion needs WebCodecs: H.264 encode and decode, and AAC decode. A browser
  that cannot do this refuses the video as `bad_clip`. The rewrite needs neither.
- Sound is never lost silently. A clip whose sound cannot be kept is refused as
  `bad_clip`, or sent without sound when `clipAudioFallback` is `'drop'`.
- AAC encoding is not available everywhere. Where it is missing, a clip whose
  audio must be re-encoded is refused as `bad_clip`, or dropped with
  `clipAudioFallback: 'drop'`.
- No WebAssembly AAC encoder is included, so the package works under a Content
  Security Policy that forbids WebAssembly.
- Bundlers must honour mediabunny's `browser` field, which disables its Node file
  module.

## Licences

MIT. The package depends on `mediabunny` 1.66.8, licensed under MPL-2.0.
