# Ogg results (family 2 of the v0.6 swarm)

Scope: Ogg files (RFC 3533) whose streams are Vorbis, Opus, Speex or Theora. One label is used,
`OGG`, for all of them. A file with any other stream (FLAC-in-Ogg, Skeleton, Kate, Dirac and
others) is refused as unsupported, as is any file that does not parse.

## What is removed and kept

| Item | Decision |
|---|---|
| Comment packet (Vorbis `\x03vorbis`, Opus `OpusTags`, Speex comment, Theora `\x81theora`) | Rewritten: same header, vendor string `mediaclean`, no comments. Each comment is reported as removed. |
| Encoder name (vendor string) | Removed and reported (`encoder_text`) unless it is already `mediaclean`. |
| Page serial numbers | Replaced with 1, 2, 3, in order of first appearance. The original value is removed. |
| Page CRC | Recomputed for each page. Input CRCs are checked, so a damaged page is refused. |
| Granule position, sequence number, flags (BOS, EOS, continued) | Kept unchanged. Page count is unchanged. |
| Audio, video and setup packets | Copied byte for byte. |
| Identification and setup headers | Kept (they hold no text). |
| Opus and Speex header packets, Vorbis setup, Theora setup | Kept and listed as structure. |

Opus `OpusTags` carries cover art in `METADATA_BLOCK_PICTURE`. That is a comment, so it is removed
with the comment packet. A comment packet that does not fit on one page is refused (see below).

## Refusals and why

| Case | Reason |
|---|---|
| FLAC-in-Ogg streams | Not supported in this version (its metadata blocks need their own rewrite). |
| Comment packet that spans two pages | Re-laying two pages could move audio packets, so it is refused. Real case: an Opus file with a large cover picture in its comments. |
| `OpusTags` with bytes after the comment list | Refused (`comment packet has extra bytes`): the bytes cannot be shown to be comments or padding. |
| Page CRC mismatch, truncated page, bytes between pages | Malformed; refused. |
| Stream that does not start with a beginning-of-stream page, or a serial number reused | Malformed or unsupported; refused. |
| Theora stream whose first packet is not a 42-byte identification header | The comment packet cannot be found at the expected place; refused as malformed. |
| Packet continuation without a start | Malformed; refused. |
| Ogg entry limit (100,000 work units) | Counted per page, once in the read pass. A file over the limit is refused with ErrLimit. |

## Counts

Real: 20 files from samples.ffmpeg.org (folders `ogg/`, `archive/`, `A-codecs/`, `avi/`,
`ffmpeg-bugs/`): 8 pass, 12 refused, 0 fail.

| Codec | Real pass | Real refused | Generated pass | Generated refused |
|---|---|---|---|---|
| Vorbis | 5 (1sec, coyote, test6, ogg++vorbis++vocal2, sample.VBR) | 0 | 1 | 0 |
| Theora | 2 (susie-exp, theora-a4_v6-k250-s0_2) | 2 (theora.ogg, theora-a4_v6-k250-s0) | 1 | 0 |
| Speex | 1 (talk109-q5.spx) | 0 | 1 | 0 |
| Opus | 0 | 2 (lvilla.opus, fs225-frontend-von-judaea.opus) | 1 | 0 |
| FLAC-in-Ogg | 0 | 1 (Yesterday.ogg) | 0 | 0 |
| Multiplexed Theora and Vorbis | 0 | 0 | 1 | 0 |

Real refusals not listed above: mgs1-sample1.ogg, mgs1-sample2.ogg and fuzzed-srate-crash.ogg (page
CRC mismatch; the first two are exactly 512 KiB, so they are truncated copies), coyote-avidump.ogg
(first page not beginning-of-stream), mmw-deadzy.ogg (comment spans two pages),
packetsize0.ogv (continuation without a start), theora-a4_v6-k250-s0.ogg and
virginradio-three-consecutive-chains.ogg (page runs past the end of the file).
Total refused: 12 real, of which 9 are malformed or truncated and 3 are unsupported (Yesterday.ogg, mmw-deadzy.ogg and fs225-frontend-von-judaea.opus).

Generated: 5 files made with ffmpeg (libvorbis, libopus, libspeex, libtheora), all pass, with a
planted canary in the title, artist, encoder and comment fields.

## Content gate

`scripts/gates/matroska_check.py` (the gate is generic; its name is historical) runs on Ogg:

- canary: the planted canary is gone (generated files only; real files have none, so NOT CHECKED);
- packets: `ffmpeg -c copy -f framemd5` on each kept stream is identical, excluding the side-data
  column. ffmpeg puts Vorbis comments into that column as metadata, so it changes when the comments
  are removed. The packet bytes and sizes are compared;
- seek: the streams match after seeking to 0.5 s;
- idempotence: cleaning the output again gives the same bytes;
- mkvinfo: not applicable (not Matroska).

## Tests and mutations

- Unit tests (`go test ./clean -run Ogg`): canary removed for each codec; pages, granules and
  sequence numbers unchanged; audio packets identical; serial renumbered; a spanning comment
  refused; an unrecognised codec refused (both at detection and in the cleaner); idempotence;
  hostile input (every truncation, 2000 bit flips). The fixture encoder is independent of the
  cleaner's encoder, with its own bitwise CRC.
- Fuzz (`go test ./clean -run '^$' -fuzz FuzzOgg -fuzztime 60s`): 706,854 executions, no failure.
- Mutations (`scripts/gates/mutate.py`, Ogg entries): 6 of 6 caught.

## Known limits

- FLAC-in-Ogg, Skeleton, Kate and Dirac are refused.
- A comment packet over one page is refused, so a file with a large embedded cover image in its
  comments cannot be cleaned yet.
- OpusTags with bytes after its comment list are refused rather than guessed at.
- Serial numbers become 1, 2, 3; this is a fixed value, not random, so it does not identify the file.
- Vorbis or Opus comments may also be present in other places: ffmpeg's side data was checked, not
  every codec-specific field.

## Reproduce

```sh
go build -o mc ./cmd/mediaclean
python3 -I scripts/gates/matroska_check.py "$PWD/mc" /path/to/ogg/corpus/*
```
