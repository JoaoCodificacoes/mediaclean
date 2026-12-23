# Rare audio results (APE, WavPack, Musepack, TAK, OptimFROG)

Scope: lossless and lossy audio formats that this cleaner does not parse. Status: **all refused**, each
with its own reason. No file in these formats is cleaned or passed through.

## Decision per format

| Format | Signature checked | Samples checked | Outcome |
|---|---|---|---|
| APE (Monkey's Audio) | `MAC ` | 1 real (exiftool `APE.ape`) | refused |
| WavPack | `wvpk` | 1 generated (ffmpeg `wavpack` encoder) | refused |
| Musepack SV7 | `MP+` | 2 real (exiftool `APE.mpc`, ffmpeg `03-Take A Chance On Me.mpc`) | refused |
| Musepack SV8 | `MPCK` | 1 real (ffmpeg `sv8/CPE.mpc`) | refused |
| TAK | `tBaK` | 2 real (ffmpeg `lostchord-tak_1_0.tak`, `lostchord-tak_2_2_0.tak`) | refused |
| OptimFROG | none | 0 (no sample on the FFmpeg sample index or in the local corpus) | not added; falls to the generic refusal "no known signature" |

For OptimFROG the signature was not added: the magic bytes could not be checked against a real file,
and an unverified signature could refuse or mis-detect other data. A file of that format is refused by
the generic detector, so the outcome is the same, but the reason is less specific.

## Why refused

Each of these formats keeps metadata in places the cleaner cannot walk completely: tags at either end
(ID3v1, ID3v2, APEv2, Lyrics3), frame or packet metadata (WavPack RIFF header and trailer blocks and
ID_ENCODER_INFO; Musepack SV8 EI, RG and CT packets; TAK metadata frames; APE's stored WAV header), and
checksums that the decoder checks. Removing a tag without walking the stream is not safe, so each format
is refused with the reason written in `clean/rare.go`.

## Gate and tests

- `TestRareAudioRefused` (clean/rare_test.go): each signature is refused with ErrUnsupported, the error
  names the format, no data is returned; both at the start of a file and after an ID3v2 tag. The
  signatures and names are written out in the test, not read from the table, so a changed entry is caught.
- Mutations in `scripts/gates/mutate.py`: APE refusal removed, TAK refusal removed, Musepack SV8 refusal
  removed, WavPack refusal removed; each CAUGHT by `TestRareAudioRefused`.
- Fuzz: the detection path is covered by `FuzzClean` (clean/fuzz_clean_test.go), which passes arbitrary
  input through `Clean`. No separate fuzz target for refusal-only formats.
- Content gate (ffmpeg decoded samples identical): not applicable, since no output is produced.

## Known limits

- Refused formats are not cleaned. A user with one of these files must strip the tags with the tool that
  wrote them.
- OptimFROG: no signature and no sample (see above).
- Counts: 6 real files and 1 generated file are checked; the ten-file target is not met for any of these
  formats, since refusal does not depend on the count and the corpus has no more samples for them.
