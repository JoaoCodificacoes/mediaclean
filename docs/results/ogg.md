# Ogg results (family 2 of the v0.6 swarm)

Scope: Ogg containers (`OggS` pages) with Vorbis, Opus, Speex, Theora and FLAC streams, and
chained links. The `clean` package reads the pages, rebuilds each link's header packets and
re-paginates them, and copies audio pages with only the serial number, sequence number and CRC
changed. Ogg Skeleton, Ogg Kate and unknown codecs are refused.

## Counts

| Set | Pass | Refused | Fail |
|---|---|---|---|
| Real public files (20) | 12 | 8 | 0 |
| Generated and adversarial files (12) | 12 | 0 | 0 |

Real files were checked with `scripts/gates/matroska_check.py` (ffmpeg framemd5 of every kept
stream, seek at 0.5 s, decode errors compared with the source, idempotence). The gate reports
`seek NOT CHECKED` for chained files (see Known limits). Generated files cover Vorbis, Opus, Speex,
Theora with Vorbis (multiplexed), FLAC in Ogg and the adversarial cases listed below.

## Refusals (real files)

Every refusal is for a damaged or non-standard file. The coordinator's target was that only damaged
files are refused, so each reason is listed.

| File | Reason | Why |
|---|---|---|
| coyote-avidump.ogg | page without a beginning-of-stream page | The first page is not BOS. The stream cannot be placed. |
| fuzzed-srate-crash.ogg | Ogg page checksum does not match | Fuzzed input, CRC wrong. |
| mgs1-sample1.ogg | Ogg page checksum does not match | Damaged sample (512 KiB, cut and CRC wrong). |
| mgs1-sample2.ogg | Ogg page checksum does not match | Same as mgs1-sample1. |
| packetsize0.ogv | page continues a packet that is not there | A page marks a continued packet with no packet before it. |
| theora-a4_v6-k250-s0.ogg | Ogg page body runs past the file | Truncated. |
| virginradio-three-consecutive-chains.ogg | Ogg page body runs past the file | Truncated. |
| theora.ogg | comment packet has the wrong header | Playable in ffmpeg, but the Theora identification header, comment and setup packets share one 5,601-byte packet, which is not the standard layout. The cleaner cannot place the comment packet safely, so the file is refused. Not damage; a layout the cleaner does not handle. |

## Real files that pass, with what was removed

- Vorbis comment (vendor string and user comments, cover art in METADATA_BLOCK_PICTURE). The
  framing bit is kept; zero padding after the framing bit is dropped with a finding.
- Opus comment (OpusTags). Trailing bytes after the comment list are dropped with a finding; the
  RFC 7845 binary-flag preservation is not supported.
- Speex comment, Theora comment (after `\x81theora`).
- FLAC in Ogg, in both layouts: the mapping packet (`\x7fFLAC`) and the older layout that starts
  with a bare `fLaC` packet. Blocks go through the same policy as native FLAC: STREAMINFO, SEEKTABLE
  and CUESHEET kept; PADDING, APPLICATION, VORBIS_COMMENT, PICTURE and unknown blocks dropped.
- Comment packets that span several pages (embedded cover art) are reassembled and replaced.
- Trailing bytes after the last page are dropped with a finding only when every link has ended with
  EOS. Otherwise the file is refused.
- Chained links (two links with the same serial) are cleaned, each link's headers rebuilt.

Results per real file are in the table above; the passing set includes Yesterday.ogg (FLAC in Ogg,
older layout), fs225-frontend-von-judaea.opus (92 MB Opus, cleaned and gated separately with a
1500 s decode timeout, because the gate's default 120 s is too short).

## Adversarial and generated cases

Each has a unit test (see `clean/ogg_test.go`): planted canary removed in each codec; page
granules and audio bytes kept; serial numbers renumbered in order of appearance; comment spanning
pages replaced; unknown codec refused; trailing bytes after EOS dropped; trailing bytes before EOS
refused; Opus trailing bytes after tags dropped; FLAC-in-Ogg filtered; chained links cleaned;
Clean(Clean(x)) == Clean(x); hostile input; fuzz target.

## Gate and mutations

- Mutation runner (`scripts/gates/mutate.py`, `MUTATE_ONLY=Ogg`): 6 of 6 CAUGHT. Entries:
  comment packet kept; serial number kept; trailing bytes not reported; unrecognised codec
  accepted; granule position zeroed; page checksum not recomputed.
- Fuzz: `FuzzOgg`, coverage-guided (built with `-fuzz=Fuzz`), fresh cache, three runs of 60 s: 444,953,
  414,034 and 513,637 executions, no failures. The earlier counts (3.7 to 4.0 million) were built without
  coverage guidance and are not reported.
- `scripts/verify.sh quick` passes.

## Known limits

- **Chained files: seek NOT CHECKED.** ffmpeg seeks inconsistently in chained Ogg files even on the
  original (its 0.5 s seek skips link 1, while decode from the start does not). The gate reports
  this as NOT CHECKED with that reason. The packet check still runs.
- **Zero-duration header packets** of chained links differ from the source in ffmpeg's framemd5 (ffmpeg
  emits them as zero-duration packets). The gate accepts differences of zero-duration packets for
  Ogg sources only.
- **Serial numbers** become 1, 2, 3 in order of appearance. This is a fixed mapping, not the
  original serial numbers.
- **Page sequence numbers** are renumbered per new serial.
- **Decode timeout.** The gate's ffmpeg calls time out at 120 s; files over about 90 MB need a
  longer timeout (fs225 needed 1500 s).
- **Layouts not handled:** Theora header packets in one packet (theora.ogg), Ogg Skeleton, Ogg Kate,
  and any codec not listed above (refused with ErrUnsupported).
- The cleaner does not read Vorbis or Opus audio, so any metadata inside audio packets (none is
  defined by these codecs) is kept.
