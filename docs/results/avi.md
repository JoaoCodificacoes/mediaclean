# AVI results (family 3 of the v0.6 swarm)

Scope: RIFF AVI files, including OpenDML (AVIX continuation segments, indx and ix index structures)
and the legacy idx1 index. The cleaner keeps an allow-list of chunks and rebuilds the file; every
index field that holds a file offset is rewritten from a map of old to new positions.

## Counts

| Set | Pass | Refused | Fail |
|---|---|---|---|
| Real public files (12) | 7 | 5 | 0 |
| Generated unit fixtures (8 tests) | all pass | by design | 0 |

Real files were checked with `scripts/gates/matroska_check.py` (ffmpeg framemd5 of every kept stream,
seek at 0.5 s, idempotence). Labels come from `mediaclean --inspect`. Canary and mkvinfo checks do
not apply: the real files carry no planted canary and are not Matroska.

## Real files that pass

| File | Removed |
|---|---|
| AV36_1.AVI | 2 stream names (strn), 2 JUNK in headers, 501 zero-filled JUNK kept for index offsets |
| Mansha.avi | 2 JUNK in headers, 56 non-zero JUNK in movi, 8 bytes of partial idx1 entry |
| avi-textinfo.avi | JUNK, INFO list (ISFT, INAM, ISBJ, IART and others), trailing JUNK after the last RIFF |
| avi-textinfo2.avi | same as avi-textinfo.avi |
| dance1.avi | ISFT header, JUNK |
| empty.avi | strn, JUNK, 442 zero bytes after the last RIFF |
| jp3.avi | 3 JUNK in headers; 3,972 zero-filled JUNK in movi kept so the ix00 index still names its data |

Index layout in these files: idx1 offsets are absolute file offsets (dance1), relative to the movi
fourcc (empty), or mixed per entry (jp3: 7Fxx entry absolute, 01wb entries relative). The cleaner
reads each entry against the original bytes and keeps the convention that names the right chunk.

## Refusals (real files)

| File | Reason | Why |
|---|---|---|
| 2-audio-streams.avi | RIFF chunk runs past the file | Truncated: the RIFF header declares 89 MB, the file is 3 MiB. |
| bivx-sm.avi | RIFF chunk runs past the file | Truncated: the RIFF header declares 719 MB, the file is 15 MB. |
| dv-avi-test.avi | RIFF chunk runs past the file | Truncated: the RIFF header declares 1057 MB, the file is 10 MiB. |
| broken_index1.avi | MPEG-4 user data in an AVI frame is not handled | The frame has a user data start code (00 00 01 B2). The MP4 cleaner has no rule for MPEG-4 Part 2 video, so the data is not removed. |
| lotr-ac3-g.avi | MPEG-4 user data in an AVI frame is not handled | Same as broken_index1.avi. |

## Decisions

- **INFO list, strn, strd, IDIT, ISMP, ID3** are removed and listed. INFO removal lists each text tag.
- **JUNK** in headers and in movi is removed and listed as padding. Zero-filled JUNK in movi is kept
  (it holds no data, and index offsets may point into it); a non-zero JUNK that an index points to
  is refused by the offset check, not silently broken.
- **Index structures.** idx1 entries are rewritten; an entry for a "rec " list points at its LIST header
  and is accepted as such; a "7Fxx" entry points at an ix chunk and is accepted as such; unused
  "7Fxx" slots with offset 0 are left as they are. A partial entry at the end of idx1 is dropped and listed.
  indx and ix base offsets and entry offsets are rewritten from the same map.
- **Trailing bytes after the last RIFF** are dropped and listed.
- **Unknown top-level and header chunks** are dropped and listed. An unknown chunk in movi is refused.
- **Frames.** Stream data chunks (`NNdc`, `NNdb`, `NNwb`, `NNpc`) are copied byte for byte.
- **H.264 and HEVC frames with SEI** (Annex B start codes) are refused, not cleaned. The MP4 cleaner's
  SEI removal works on length-prefixed samples; AVI frames use Annex B, so it cannot be reused
  directly. No real H.264 AVI sample was among the 12 files; the refusal is covered by a unit test.
- **MPEG-4 Part 2 user data** (00 00 01 B2) is refused, as above.

## Gate and tests

- Canary: `TestAVIRemovesCanaryEverywhere` (planted in strn, strd, INFO, both JUNK kinds, IDIT, ISMP
  and a trailing IDIT). Passes.
- Index: `TestAVIKeepsFramesAndIndexValid` checks frames byte for byte and every idx1 entry, with
  relative and absolute offsets, and a movi JUNK ahead of the frames so that offsets move.
- Idempotence: `TestAVICleanIsIdempotent`.
- Hostile input: truncated RIFF, huge sizes, LIST without a type, bad index; each returns an error.
- Refusals: truncated file, MPEG-4 user data, H.264 SEI.
- Fuzz: `FuzzAVI`, 60 s, 616,526 executions, no failures.
- Mutations: `scripts/gates/mutate.py` with `MUTATE_ONLY=AVI`, 6 of 6 CAUGHT: strn kept; truncated
  RIFF accepted; MPEG-4 user data accepted; H.264 SEI accepted; non-zero movi padding kept; index
  offsets not rewritten.
- `scripts/verify.sh quick` passes.

## Known limits

- Only the 12 real files and the unit fixtures were checked. The generated set is the fixtures in
  `clean/avi_test.go`, not separate files on disk.
- MPEG-4 Part 2 user data and H.264/HEVC SEI in AVI frames are refused rather than removed.
- Three of the 12 real files are truncated copies: they are refused. No complete copy was fetched.
- ASF/WMV, raw ADTS and the APE family are not in this file.
