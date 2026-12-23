# ASF results (family 4 of the v0.6 swarm)

Scope: ASF files, the container of Windows Media video (WMV) and audio (WMA). The cleaner keeps the
header's stream properties, the simple index and the data packets with their size and number. It
drops every other header object by name, zeroes the padding and identifying fields, and rewrites the
frames of codecs that carry metadata in their payload. Files with content encryption (DRM) are
refused.

## Counts

| Set | Pass | Refused | Fail |
|---|---|---|---|
| Real public samples (18 files) | 11 | 7 | 0 |
| Adversarial files built for this family (9) | 9 | 0 | 0 |

The cleaned real samples and the adversarial files pass two gates:
- the frame gate (`scripts/gates/matroska_check.py`): ffmpeg packets or decoded frames of every stream
  are identical, seeking at 0.5 s matches, and a second clean changes nothing;
- the playback-properties gate (`scripts/gates/props_check.py`): ffprobe's view of every kept stream
  (codec, dimensions, sample and display aspect ratio, pixel format, colour, rotation, dispositions,
  sample rate, channel layout, frame rates) and the duration are unchanged. The frame gate alone
  missed a lost aspect ratio (`adv/asf5/wide.wmv`, 64:45), which is why this gate exists.

Not inspected, listed in the report by FourCC (copied, with a finding):
- `MP43` (Microsoft MPEG-4 v3, no cleaner): 4 real samples. Copied with a finding
  "NOT INSPECTED (no cleaner)". A file with extra bytes for such a codec is refused instead.
- `WMV1`, `WMV2`, `WMV3`, `WVC1`, `WMVA`, `WMVP`, `WVP2` (Windows Media video): copied with a finding
  "copied, not inspected". VC-1 user-data start codes are not checked.
- Uncompressed formats (BI_RGB and the YUV FourCCs in the list `aviIsNoTextCodec`): copied, with
  the finding that they have no place for text.

Refused (7), each with its reason:
- `Saolin.audio_0x75-VoxwareMetaSound.V4CC_MP42.asf`: the MPEG-4 video object 55 starts with a
  compressed payload (replicated data length 1). Such a payload carries no size, and no earlier
  payload of the object gives one, so the object's frame boundaries cannot be checked. Refused as
  unsupported ("media object has a gap or overlap"). The message is imprecise; the cause is the
  compressed payload without a size.
- `The_Matrix_2.asf`, `e.asf`, `new_fileformat.asf`, `wmapro-in-wmavoice.wmv`: the data object declares
  more bytes than the file holds. The public copies are cut short (the 3.6 MB `e.asf` declares 30 MB);
  a second download gave the same size. Refused as malformed.
- `welcome3.wmv`: MPEG-4 video whose compressed payloads (replicated length 1) belong to objects
  with no sized payload in the file. Their size cannot be known, so the file is refused rather than
  guessed (it passed before M4S2/MP4S were processed as MPEG-4).
- `img_0001.asf`: the header GUID is damaged, so the file is not recognised as ASF and is refused as
  unsupported. A damaged header is not repaired.

## Decisions

- **Header objects, by name**
  - File properties: kept; file ID and creation date zeroed; file size set to the output length; the
    seekable flag (0x02) is set when a simple index is kept and cleared otherwise.
  - Metadata: the metadata object, metadata library and extended content description keep only
    playback values with a fixed name, a numeric type and a range check: AspectRatioX and AspectRatioY
    (1 to 65535), IsVBR (0 or 1), WM/WMADRCPeakReference, WM/WMADRCPeakTarget,
    WM/WMADRCAverageReference, WM/WMADRCAverageTarget (numeric), and DeviceConformanceTemplate when
    it is one of the known profile names. Everything else (including WM/EncodingSettings) is dropped
    and listed. The language list is kept only when its names are RFC 1766 style tags; otherwise the
    stream language index is cleared.
  - Stream properties: kept with the codec data checked. The four reserved bytes are written as zero.
    The type-specific data must fill its declared length; the error-correction data is kept and listed.
    Video type-specific data is an 11-byte video media type header plus a BITMAPINFOHEADER and its
    palette; its extra bytes follow the AVI rules (see below). Audio data (WAVEFORMATEX and extra bytes)
    is kept and listed. Unknown stream types are copied and listed.
  - Header extension: rebuilt. Its reserved field must be 6. Metadata, metadata library, extended
    content description, markers, script commands, padding and language list are dropped and listed.
    Extended stream properties keep their embedded stream properties object, which holds the codec
    parameters of some streams (without it ffmpeg lost a stream in `asf_with_chapters.wmv`). Their stream
    names and payload-system entries are dropped and listed.
  - Content description, extended content description, codec list, content branding, padding: dropped
    and listed.
  - Error correction object: kept.
  - Unknown top-level objects: dropped and listed.
- **Encryption**: content encryption and extended content encryption objects, at top level or in the
  header extension, refuse the file.
- **Simple index** (33000890-E5B1-11CF-89F4-00A0C90349CB): kept after the data. Its size must equal 56 plus
  six bytes per entry; each entry's packet number must be below the packet count (0xFFFFFFFF is an empty
  entry, as in `quicktime.wmv`) and each count within the maximum. Its file ID is zeroed. The layout was
  checked on `welcome3.wmv` and `quicktime.wmv`.
- **Index object** (D6E229D3-35DA-11D1-9034-00A0C90349BE): dropped and listed. Its layout was not verified
  on the samples, so it is not kept.
- **Other objects after the data, and trailing bytes**: dropped and listed.
- **Data packets**: each packet keeps its size and count. The packet header is read as the spec describes:
  length flags, property flags, optional packet length, sequence, padding length, send time and duration.
  The padding is zeroed. A packet length larger than the packet, or a header that runs past the packet,
  refuses the file. The data object's reserved bytes must be 0x01 0x01, and its packet count must match
  the region. Its file ID is zeroed.
- **Payloads of processed streams**: a media object of a Motion JPEG, MPEG-4 or H.264/H.265 stream is
  reassembled from its fragments (a media object number can be one byte and wrap, so each object start is
  counted as a new generation), checked for size and contiguous coverage, rewritten in place and copied
  back at the same length. A compressed payload takes the size of its object from the other payloads. If
  an object cannot be checked, the file is refused.
  - Motion JPEG: COM and APP1 to APP13, APP15 segment payloads are zeroed; APP0 (JFIF) and APP14 (Adobe)
    are kept.
  - MPEG-4 Part 2 (MP4V, MP42, DIVX, DX50, XVID, 3IVX, 3IV2, FMP4, M4S2, MP4S): user data is zeroed,
    except an encoder name that decoders need (kept with a finding). The codec data after the
    BITMAPINFOHEADER (biSize counts it) is rewritten the same way.
  - H.264 and H.265: SEI is neutralised with the rule the AVI and ISO cleaners use; parameter sets are kept.
    In the format data, an Annex B extra-data block is neutralised, an `avcC` record (first byte 1) is kept
    and listed, and any other extra bytes refuse the file.
  - WMV1/2/3, VC-1 and other known or unknown video codecs: copied; unknown codecs with extra data refuse
    the file.
  - Audio payloads (WMA) are copied.
- **Packet payloads of other streams** are copied byte for byte.

## Gate and tests

- Canary: `TestASFRemovesCanaryEverywhere` plants the canary in content description, extended content
  description, codec list, content branding, padding, header-extension metadata, markers, script
  commands, a stream name, a padding object, the packet padding and an index object after the data.
  None survives.
- File ID and creation date: `TestASFZeroesFileIDAndCreationDate`.
- Simple index: `TestASFKeepsSimpleIndex` (kept, file ID zeroed, seekable flag set; an entry beyond the
  data refuses the file).
- Processed frames: `TestASFRewritesProcessedFramesInPlace` (Motion JPEG comment and MPEG-4 user data
  zeroed, frame length unchanged).
- Stream reserved bytes: `TestASFStreamReservedZeroed`.
- Refusals: `TestASFRefusesEncryptedContent`, `TestASFRefusesTruncatedData`, `TestASFPacketPadding`.
- Fuzz (`FuzzASF`, coverage-guided, built with `-fuzz=Fuzz`, fresh cache per run, 60 s, GOMAXPROCS=2):
  - Run 1: 364,572 executions. Run 2: 818,688. Run 3: 3 executions (see below). No failures.
  - Repeats with a fresh cache: 368,656 and 4 executions; no failures.
  - One repeat with `-test.fuzzminimizetime 0`: 247,850 executions, 441 new coverage inputs, no failures.
  - The short runs are the fuzzer's minimisation (default up to 60 s per new input), during which the
    execution counter does not move. The stalled input replays in 0.00 s through the test harness, so the
    cleaner is not slow on it. This is the fuzzer's behaviour, not a hang in the cleaner, but the
    explanation is inferred from these runs.
  - No failing input was written.
- Mutations: `scripts/gates/mutate.py` with `MUTATE_ONLY=ASF`: 18 of 18 CAUGHT (the 15 below, plus
  the playback record, the M4S2 list and the BITMAPINFOHEADER extra bytes); earlier: 15 of 15 CAUGHT (packet padding not
  zeroed; padding length ignored; packet length ignored; file ID kept in file properties; creation date
  kept; file ID kept in data object; simple index entries unchecked; seekable flag not set; stream
  reserved bytes copied; JPEG comment not zeroed; MPEG-4 user data not zeroed; index object kept;
  embedded stream properties dropped; top-level encryption not refused).

## Known limits

- No standalone `.wma` sample was found in the corpus; `b.wma` is an adversarial file built for the
  family. Audio-only ASF is covered by the adversarial file only.
- The gate checks decoded streams with ffmpeg. It does not check the header parts the decoder ignores;
  those are removed by the allow-list and listed.
- The index object is dropped without a layout check. Players may seek more slowly on a file whose index
  object is dropped, but the simple index is kept.
- Chapters (marker and script-command objects) are dropped with the header extension; the cleaned file
  has none. This is metadata removal, reported as such.
- VC-1 and Windows Media video frames are copied without inspection; their extra data is kept and listed.
- Saolin-type files (compressed payloads without a size) are refused rather than checked.
- Four real samples are truncated on the public server and their full versions were not obtained, so
  their cleaning is untested (refused, not failed).
- Not handled: DRM-protected files (refused); XWMA (a different container, not cleaned by this family);
  damaged headers (refused, not repaired).
