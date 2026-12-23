# ISO base media: MP4, MOV, M4A, M4V, M4B, 3GP, 3G2, F4V

Removed: udta location and user data, meta, metadata tracks (GPS and provenance
kinds) that the output does not need, creation and modification times (zeroed),
the QuickTime sample entry vendor code, hdlr manufacturer field, AMR decoder config
vendor and version, free and skip padding, sidx, mfra, top-level uuid.

Kept: sample bytes, in their original order per track, copied whole into one new
mdat. The chunk table (stco or co64) is rewritten with the new offsets; its entry
count and width do not change, so the moov length is the same on both layout passes.

Refused: encrypted sample entries; external data references; QuickTime sound
description version 1 or 2 (sample sizes cannot be trusted); more than 64 bytes of
media data that no kept track describes (may be audio or video read wrongly); chunks
outside media data; truncated boxes; fragmented files with absolute base offsets.

Known limits:
- Raw AAC inside MP4 is not parsed: an encoder name written into an AAC fill element
  would not be seen. The tags gate reads the name only where exiftool reports it, so
  it can miss a name in the sample data. Not checked by the canary gate.
- H.264 and H.265 SEI messages can carry encoder text. The cleaner does not scan
  them yet. Corpus files with SEI text have not been checked.
- Fragmented files keep moof and mdat verbatim, so anything inside them is kept.

Checks: `same` (packets of every stream), `recover` (ISO top-level boxes), `decodes`
(ffmpeg -xerror), `tags`. Bounded exhaustive check of the chunk layout in
clean/iso_layout_test.go. Mutations caught: sample bytes altered, creation times not
zeroed, undescribed-media bound removed, containment check removed, vendor not cleared.
