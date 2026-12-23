# ASF results (family 4 of the v0.6 swarm)

Scope: ASF files, the container of Windows Media video (WMV) and audio (WMA). The cleaner keeps the
header's stream properties and the data packets; it drops every other header object by name and
zeroes the padding inside each packet. Objects after the data (index objects) are dropped. Files
with content encryption (DRM) are refused.

## Counts

| Set | Pass | Refused | Fail |
|---|---|---|---|
| Real public samples (18 files, 18 copies cleaned) | 13 | 5 | 0 |

The 13 cleaned samples pass the content gate (`scripts/gates/matroska_check.py`): ffmpeg packets
and decoded frames of every stream are identical, seeking at 0.5 s matches, and a second clean
changes nothing.

Refused (5):
- `e.asf`, `new_fileformat.asf`, `wmapro-in-wmavoice.wmv`, `The_Matrix_2.asf`: the data object
  declares more bytes than the file holds (the public copies are cut short; the 3.6 MB `e.asf`
  declares 30 MB). Re-downloading gave the same size. Refused as malformed, as the rule says.
- `img_0001.asf`: the header GUID's last eight bytes are damaged, so the file is not recognised as
  ASF and is refused as unsupported (no known signature). A damaged header is not repaired.
- `ergon.xwma` is a RIFF/XWMA file, not ASF: refused as unsupported. No cleaner for it exists yet.

## Decisions

- **Header objects, by name**
  - file properties: kept; the file ID and creation date are zeroed; the file size is set to the
    output length.
  - stream properties: kept verbatim (codec parameters).
  - header extension: rebuilt. Metadata, metadata library, extended content description, markers,
    script commands, padding and language list are dropped and listed. Extended stream properties
    keep their embedded stream properties object (it holds the codec parameters of some streams;
    without it ffmpeg lost a whole stream in `asf_with_chapters.wmv`). Their stream names and
    payload-system entries are dropped and listed.
  - content description, extended content description, codec list, content branding, padding: dropped
    and listed.
  - error correction object: kept.
  - unknown top-level objects: dropped and listed as unknown blocks.
- **Encryption**: content encryption and extended content encryption objects, at top level or in the
  header extension, refuse the file (ErrEncrypted).
- **Data packets**: each packet keeps its size. Its header is parsed (error-correction block, length
  flags, property flags, optional packet length, sequence, padding length, send time, duration). The
  data ends at the packet length field when present, else at the packet end; the padding is the last
  padding-length bytes of the data, and everything after the data is zeroed. A packet length larger
  than the packet, or a header that runs past the packet, refuses the file. The file ID in the data
  object is zeroed.
- **Objects after the data**: index objects (simple index, index) and any other object after the data
  are dropped and listed. Trailing bytes that do not form an object are dropped and listed.
- **Packet payloads and stream properties** are never modified except as above.

## Gate and tests

- Canary: `TestASFRemovesCanaryEverywhere` puts the canary in content description, extended content
  description, codec list, content branding, padding, header-extension metadata, markers, script
  commands, a stream name, a padding object, the packet padding and an index object after the data.
  None survives. The stream properties and the packet payload are kept byte for byte, and the
  output cleans again to itself.
- File ID and creation date: `TestASFZeroesFileIDAndCreationDate`.
- Refusals: `TestASFRefusesEncryptedContent` (top level), `TestASFRefusesTruncatedData`,
  `TestASFPacketPadding` (packet length field).
- Fuzz (fresh cache, three runs of 60 s): `FuzzASF`, about 3.2 to 3.4 million executions per run,
  no failures.
- Mutations: `scripts/gates/mutate.py` with `MUTATE_ONLY=ASF`: 9 of 9 CAUGHT (packet padding not
  zeroed; padding length ignored; packet length ignored; file ID kept in file properties; creation
  date kept; file ID kept in data object; objects after data kept; embedded stream properties
  dropped; top-level encryption not refused).

## Known limits

- No standalone `.wma` sample was found in the corpus; audio-only ASF is covered by the samples that
  carry audio streams. `quicktime.wmv` has one stream and passes.
- The gate checks decoded streams with ffmpeg. It does not check the parts of the header the decoder
  ignores; those are removed by the allow-list and listed.
- Chapters (marker and script-command objects) are dropped with the header extension. ffmpeg showed
  them in `asf_with_chapters.wmv`; the cleaned file has none. This is metadata removal, reported as
  such.
- The data-packet layout follows the ASF specification. The samples exercise both packet forms
  (with two bytes of error-correction data, and without), checked by the gate on 13 files. A packet
  length field shorter than the packet is seen only in `p_meth_miller_010120.asf` (286 bytes in a
  1280-byte packet) and in the unit test; a larger one is refused by the unit test only.
- Four samples are truncated on the public server; their full versions were not obtained, so their
  cleaning is untested.
- Not handled: DRM-protected files (refused); XWMA (a different container); damaged headers (refused,
  not repaired).
