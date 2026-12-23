# Audio: WAV, AIFF/AIFC, FLAC, MP3

WAV: keep fmt, data, fact, cue, smpl, inst; remove LIST INFO and adtl text, bext, iXML,
axml, id3, junk. RIFF size checked against the file. ds64 is refused.

AIFF/AIFC: keep COMM, SSND, MARK, INST, FVER, CHAN, SKIP; remove NAME, AUTH, (c),
ANNO, COMT, ID3, APPL. AIFC compression must be on the accepted list in
clean/aiff.go (NONE, twos, sowt, raw, fl32, FL32, ulaw, ULAW, alaw, ALAW, G726). Each
entry was verified on a corpus file with ffmpeg decode and identical packets.
DWVW and others are refused.

FLAC: keep STREAMINFO, SEEKTABLE and CUESHEET (structure); remove PADDING,
APPLICATION, PICTURE. VORBIS_COMMENT tags are removed, the vendor string is removed.
Audio frames are walked one by one (clean/flac_frame.go): each frame's header CRC-8,
every subframe, the zero padding and the footer CRC-16 must check out. Frames are copied byte
for byte. Bytes before the first frame and after the last one are dropped and reported (ID3v1,
APEv2 and Lyrics3 tails are named). A damaged frame, or a valid frame after a gap, is refused.
flac -t in the recover gate checks the frames and the MD5 signature.

MP3: remove the ID3v2 prefix, ID3v1, APEv2 and Lyrics3 tails. Layer III frames are
walked with the bitrate and sample-rate tables; frames are copied byte for byte. Xing
and Info frames are kept (structure). Free-format and layer I/II streams are refused.

Raw ADTS AAC is refused in v0.2.0 (see iso-media.md for the reason).

Checks: `same` (media packets), `recover`, `decodes`, `tags`. Mutations caught: WAV
LIST INFO kept, AIFC compression not checked.
