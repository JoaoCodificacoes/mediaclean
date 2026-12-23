# mediaclean (browser)

Checks and shrinks photos, GIFs and short video clips in the browser before
upload. Go server package: see the repository README.

```ts
import { prepareFile, FileRefused } from 'mediaclean';

const { type, body } = await prepareFile(file, { signal, onProgress });
```

**This package does not remove metadata from GIFs, or from videos that already fit the limits: they are
sent unchanged, with any GPS position and comments. Always run the Go package on the server before you
store or show an upload.**

- Photos are redrawn as JPEG, which shrinks them and drops metadata.
- GIFs pass through unchanged.
- An MP4 with H.264 video and AAC or no audio, within the limits, passes through
  byte for byte.
- Other videos (MP4, MOV, WebM) are converted to H.264 MP4 with the short side at
  most 720, never enlarged, metadata removed, and rotation baked in. A clip longer
  than `clipMaxDuration` is refused, not trimmed.

Errors: `FileRefused` with `code` `too_large`, `bad_photo`, `bad_clip` or
`too_long`. A bad option throws `RangeError`. Cancellation rejects with the
signal's reason.

## Limits

Defaults: `maxBytes` 5,000,000; `photoSide` 2048; `photoQuality` 0.85;
`clipMaxDimension` 1920 (long side); `clipHeight` 720 (short side);
`clipMaxDuration` 20 seconds. See `defaultOptions`.

## Browser requirements and limits

- Conversion needs WebCodecs: H.264 encode and decode, and AAC decode. A browser
  that cannot do this refuses the video as `bad_clip`; it is never sent silently
  without sound.
- AAC encoding is not available everywhere. Where it is missing, a clip whose
  audio must be re-encoded is refused as `bad_clip`.
- No WebAssembly AAC encoder is included, so the package works under a Content
  Security Policy that forbids WebAssembly.
- Bundlers must honour mediabunny's `browser` field, which disables its Node file
  module.

## Licences

MIT. The package depends on `mediabunny` 1.66.8, licensed under MPL-2.0.
