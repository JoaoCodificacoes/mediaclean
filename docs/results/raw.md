# Camera raw results: DNG, CR2, NEF

Decoder for the proof: LibRaw 0.22 through rawpy 0.28 (PyPI). The gate is
`scripts/gates/dng_libraw.py SOURCE OUTPUT`. It decodes both files and compares the
raw sensor values, the black and white levels, the colour matrices, the camera and
daylight white balance, the raw pattern, the RGB to XYZ matrix and the rendered
output (16-bit, camera white balance, no auto-bright). A source that renders
differently on each run cannot prove its rendering, so the rendered output is
reported as not checked for that file.

Samples come from raw.pixls.us. Each file's SHA-256 matches that site's
`filelist.sha256`. The site lists its samples as CC0 by default; the per-file licence
was not checked. The samples are not committed.

## DNG (cleaned)

Six files from six makers, all under 25 MB.

| Sample | Size | Result |
|---|---|---|
| Panasonic DMC-LX1 `P1080763.dng` | 8145476 | same, 9 facts, rendered output |
| Nikon D80 `DSC_0143.dng` | 8283990 | same, 9 facts, rendered output |
| Ricoh GR `R0003611.DNG` | 12129815 | same, 9 facts, rendered output |
| Sigma fp `A002_648_...10bit.DNG` | 10538496 | same, 9 facts, rendered output |
| Samsung G935F `20170403_104110.dng` | 18883776 | same, 9 facts, rendered output |
| Fujifilm X100S `DSCF9505.dng` | 20729906 | raw facts same; rendered output not checked (LibRaw renders this source differently on each run) |

SHA-256: Panasonic `ac7ffeacc04b40201eede7f69e72bdead578d274cff78907e6d11a4fe5c534e1`,
Nikon `5095ca264e763624cd3aa62940286dd1bcff4504eefa1ce61cbb72f50f8426bb`,
Ricoh `7ceec1ea31c56b6e0414202504581b915f17818ffe018b4c8bba1393332c405e`,
Sigma `4785a8ab38e5a28db9382cc0749f9b6c0bcbe3ba04da4280cadf965f34fed8d2`,
Samsung `843617c8b572320b7badfb4ac2eda19479f5804a1dabb909c861bde23ed30561`,
Fujifilm `7adec564bbf74858c70b5a01a2b744000f8057303169fc70d91bde7cb435530f`.

What is kept: the image structure; the DNG tags a decoder needs (DNGVersion,
UniqueCameraModel, CFA pattern and layout, black and white levels, colour matrices,
calibration, the calibration illuminants, AsShotNeutral, active area, masked areas,
forward matrices, opcode lists); Make and Model (listed as kept). The preview JPEG
goes through the JPEG cleaner.

What is removed: the serial number, the raw-data unique ID, the original raw file name
and data, the vendor private block (DNGPrivateData), the preview application and
settings, the preview and original-file digests, the preview date, and the usual TIFF
identifiers (date, software, XMP, IPTC, Exif, GPS).

Findings: a missing calibration tag (CameraCalibration1 and 2, 50723 and 50724) changed
the daylight white balance on the Fujifilm sample, so they are kept. The Samsung
`UniqueCameraModel` string holds firmware-like codes; it is kept as the model name and
is a known leftover.

## CR2 (cleaned, in place)

Four Canon files were tested. Canon cleaning is in place: offsets and lengths do not
move, and the maker-note offsets stay valid.

Design: claim-based. Each kept structure (header, IFD tables, kept out-of-line values,
strips and JPEGs) is a live byte span. Every byte outside a live span is zeroed and
counted in a finding ("CR2 bytes no structure uses, zeroed", non-zero bytes only). Bytes
after the last live span are cut off and counted as trailing. Overlapping live spans are
refused. The span check sorts once, so it is O(n log n) in the number of spans; a test
with 200000 spans checks that it stays within a few seconds.

| Sample | Result |
|---|---|
| Canon PowerShot S2 IS `IMG_1107.CR2` (6611520) | same, 9 facts, rendered output |
| Canon EOS 40D `_MG_0154.CR2` (5805950) | same, 9 facts, rendered output |
| Canon EOS 7D Mark II `capture000108.cr2` (9857862) | same, 9 facts, rendered output |
| Canon EOS-1D Mark II `RAW_CANON_1DM2.CR2` (6953301) | refused: the raw strip does not start with a JPEG marker |

The repository lists 95 CR2 files under 25 MB; these four were chosen from four different
Canon bodies. Only a few bodies were tested, so other Canon bodies may need more maker-note
entries. The cleaned files pass a second pass unchanged.

Kept: the image and raw structure (including 0xc5d8, 0xc5d9, 0xc5e0, 0xc640, 0xc6c5,
0xc6dc), Make, Model and the Canon model ID, and the maker-note entries CameraSettings,
ShotInfo, SensorInfo and ColorData.

Removed: date, GPS, software, copyright, the owner name, the firmware version, the serial
number, the file and directory indices, the shutter count, and the camera information
(0x000d). The JPEG preview and thumbnail go through the JPEG cleaner. The lossless raw
strip is only checked for APP and COM segments.

Zeroed fields: inside the kept CameraSettings (0x0001) and ShotInfo (0x0004) entries,
every SHORT after the first (the length) is zeroed and reported. These hold exposure,
ISO, lens, self-timer, flash and white balance mode settings. LibRaw decodes the three
tested files identically with those fields zeroed. darktable is not installed here and
was not checked, so the fields are zeroed on the LibRaw proof alone. Kept SensorInfo and
ColorData are not zeroed: the decoder reads them.

Findings: removing the whole maker note changes the sensor data and the white balance on
two bodies. The allow-list above was derived from the 40D and the 1D Mark II; the 7D
Mark II needed the model ID (0x0010), which is therefore kept.
exiftool warns "possibly incorrect maker notes offsets" on the cleaned files. LibRaw
decodes them identically, so the warning is treated as a tool note, not a fault.

Tests: generated CR2 files (clean/cr2_build_test.go) carry canaries in the unclaimed
gap, the tail, GPS, date, software, owner, firmware, camera information, the preview
Exif, and the removed maker-note entries. The tests check that no canary survives, that
Make, Model and the kept maker-note tags remain, that the CameraSettings fields are
zeroed, that a second pass changes nothing, and the hostile cases (IFD loop, huge IFD
count, huge value count, offset near 2^32, overlapping strip). FuzzCR2 is in
clean/fuzz_cr2_test.go; DNG seeds are in FuzzTIFF.

## Canon CR3 (cleaned, in place)

CR3 is an ISO-BMFF file. The cleaner works on an allow list. Each box is decided: kept
(a known structure that is parsed), zeroed and listed (an unknown or dropped box), or
refused. Each TIFF block keeps only the entries whose tag, type and count are on the list.
Every byte of the output is either claimed by a decision or zeroed and counted, so no
unreferenced bytes survive. The file size does not change, and no offset moves.

The CRAW image tracks are copied byte for byte.

Tested on seven Canon bodies, each with the LibRaw gate's nine facts identical, rendered
output included (`scripts/gates/dng_libraw.py`): EOS M200 `_MG_2233.CR3` (0585a468), EOS R10
`IMG_6310.CR3`, EOS R6 Mark III `IMG_4241.CR3`, EOS R50 V `IMG_0034.CR3`, EOS R100
`_MG_2195.CR3`, EOS 90D `Canon-90D-RAW-ISO-100.CR3`, EOS 200D Mark II `_MG_3608.CR3`.
A file of any other model is refused, because its layout has not been tested.

Tag counts from `exiftool -ee -a -u -G1 -s`, before and after cleaning:

| Body | Before | After |
| --- | --- | --- |
| EOS M200 | 641 | 410 |
| EOS R10 | 695 | 411 |
| EOS R6 Mark III | 694 | 410 |
| EOS R50 V | 670 | 412 |
| EOS R100 | 640 | 409 |
| EOS 90D | 666 | 408 |
| EOS 200D Mark II | 643 | 408 |

Many of the remaining tags are dates and track fields that now read as zero, and the
track tags of the timed-metadata track. No serial number, owner, firmware, artist,
copyright, GPS or date value is left in the tested bodies.

Kept:
- Make and model (CMT1 0x10f, 0x110), size, orientation, resolution.
- Exif capture tags (CMT2, allow list): exposure, aperture, ISO, focal length, flash,
  lens, colour space and image size.
- Maker-note tags (CMT3): CameraSettings 0x1, ShotInfo 0x4, model ID 0x10, ProcessingInfo
  0xa0, SensorInfo 0xe0 (sensor size and crop, needed by the R6 Mark III).
- The three colour records of CTMD (types 0x01010007-9) and their TIFF entries on the list
  (0xa406, 0x4001, 0x4005, 0x000d, 0x4015, 0x4033, 0x402e). The gate reads these for the
  white balance. Record 0x01010007 also holds a nested maker-note TIFF block, cleaned with
  the CMT3 list.
- The track sample descriptions (CRAW, CTMD) and the sample tables of the one-sample layout.

Fixed boxes: these are checked, and their bytes are written as the tested values, so a
planted value in them is replaced. The seven bodies share the bytes (ftyp, vmhd, dref,
CCTP, mvhd after its dates, the tkhd fields other than the track id, width and height, the
hdlr fixed fields, the CRAW sample header and the CMP1 body). The checks that vary:
- hdlr: the handler type is vide, soun or meta; the rest of the fixed part is zeroed.
- tkhd: the track id equals the track's position (1 to 4); width and height are at most 16384.
- CTBO: five entries; each index equals its position; each offset and size lies inside the file.
- CRAW sample entry: the visual header matches the tested bytes apart from the size and the
  width and height (at most 16384); the four-byte gap is one of the two tested values.
- CMP1: the tested bytes; four 16-bit sizes at most 16384; five enum-like bytes limited to the
  values seen on the tested bodies.

Removed, zeroed and listed: THMB; the XMP packet; the other Canon uuid children (CNCV, free
and any unknown box); in each raw track's CRAW sample entry, CDI1 (with IAD1 inside it), JPEG
and free children; CMT4 (GPS, header kept); CMT1 DateTime, Artist and Copyright; the other
CMT2 and CMT3 entries; the creation and modification times of mvhd, tkhd and mdhd; the hdlr
handler name; the other CTMD records (types 1, 3, 4, 5); the preview JPEG and the JPEG
track's APP segments other than JFIF, ICC profile and Adobe; top-level free and unknown boxes;
and every byte that no box or table refers to.

Refused, not cleaned: big-endian TIFF blocks, a model not on the tested list, any track
layout other than one sample in one chunk, a fourth track that is not CTMD, a fifth or later
track, a box size that runs past its parent, a TIFF value that points into its header or
entry table, an IFD table that overlaps another TIFF header, a result that would create a
TIFF header, a model name that runs past its block, a fixed box whose size or value is not
the tested one (CTBO offsets outside the file, a hdlr type other than vide, soun or meta, a
track id that is not its position, a width or height above 16384, a CRAW header that differs,
a CMP1 byte or size outside the tested values), and a sample that overlaps a region the
cleaner changes.

Not done yet: the element-level zeroing of the CameraSettings (0x1) and ShotInfo (0x4) entries
(sequence number, camera temperature, self timer, flash guide number, auto-rotate, record and
easy mode, control mode). The maker-note tags are kept whole for now.

Found on the way: in the first colour record, the bytes after IFD0 hold a next-IFD pointer
and a further value. Clearing them changed the white balance (the gate failed on the M200).
The pointer now moves with the kept entries and is not followed. The same record also holds
a nested maker-note TIFF block that IFD0 does not reference; it is cleaned with the CMT3 list.
The R6 Mark III needs SensorInfo (0xe0) for its crop. The gate passes without FileInfo (0x93)
and AF data (0x26) on the tested bodies.

## NEF (refused)

| Sample | Result |
|---|---|
| Nikon D200 (8949599) | refused: sensor (CFA) |
| Nikon D2Xs (10496828) | refused: sensor (CFA) |
| Nikon Z5 II, High Efficiency (8875008) | refused: sensor (CFA); this LibRaw cannot decode the source ("data corrupted") |
| Nikon Z50 II, High Efficiency (17646080) | refused: sensor (CFA); this LibRaw cannot decode the source |

Why the two older bodies are not cleaned. Their maker note holds the serial number (0x1d)
and the shutter count (0xa7). Removing either one, and removing both, changes LibRaw's
camera white balance (`camera_wb`) on the D200 and on the D2Xs. The serial and the shutter
count are therefore needed to decode, so the file cannot be cleaned without changing the
picture. Keeping them would keep the identifiers the cleaner exists to remove.
Removing the whole maker note also breaks decoding of the D200 (LibRaw reports corrupted
data). The cause was not traced; compressed NEFs may read their curve from the maker note.

Encrypted maker notes: the older bodies are not encrypted here. The newer High Efficiency
files are not decodable by this LibRaw, so their encryption could not be checked.

## Sony ARW (cleaned for twenty bodies)

Cleaned in place (`clean/arw.go`, `clean/arw_sr2.go`). A body is accepted only when the LibRaw gate
(nine facts) passes on its cleaned output, on fresh output. Passing bodies (samples from
raw.pixls.us, CC0): DSC-HX95, DSC-RX100M7, DSLR-A700, DSLR-A900; ILCE-1, ILCE-6000, ILCE-6300,
ILCE-6400, ILCE-6600, ILCE-6700, ILCE-7C, ILCE-7M2, ILCE-7M3, ILCE-7M4, ILCE-7RM2, ILCE-7RM3,
ILCE-7RM4, ILCE-7RM5, ILCE-7SM3, ILCE-9. Covered: packed (32767), uncompressed (1), lossless
compressed with tiles (compression 7: ILCE-6700, 7M4, 7RM5).

Refused by name: DSLR-A100 (the raw pointer 0x14a does not lead to a sub-IFD). Any other Sony body is
refused until its layout is tested.

What is kept, beyond the LibRaw identity:
- Raw IFD: image structure, the raw strip or the tiles (0x142 to 0x145), black and white level
  (0x7310, 0x7313), the raw type and format (0x7000, 0x7001, 0x7011, 0x7020), the image size and
  crop (0x7038, 0x74c7, 0x74c8, 0xc61f, 0xc620), the CFA pattern (0x828d, 0x828e), 0x7316 and the
  lens correction tables 0x7031 to 0x7037 (these describe the lens used). Each is kept only with
  a numeric type and a small size; the CFA pattern 0x828e may be BYTE with at most 16 bytes.
- SR2 sub-IFD: only known picture tags with the expected type and count (the table in
  `clean/arw_sr2.go`, from exiftool's Sony SR2SubIFD names and the twenty gated samples): black
  level 0x7310, white balance 0x7312 and 0x7313 and presets 0x7820 to 0x782d, colour matrix 0x7800,
  white level 0x787f, lens corrections 0x797d, 0x7980 and 0x7982 (these describe the lens used).
  Unknown tags are dropped even when they hold numbers (counters, serials, lens IDs). The 0x7302
  and 0x7303 tags are not kept: no tested body has them, so their type and count are unknown.
- Maker note: only the model ID (0xb001, a SHORT code). Every other maker-note tag is zeroed. The model ID is kept only with its SHORT type.
- IFD0: make, model, orientation, structure and the pointers.

What is dropped: software and dates, the Exif tags except the maker-note pointer, the GPS block,
IFD1, the SR2 string tags, the other SR2Private entries (0x7202, 0x7220, 0x7240 to 0x7251, which
on the A900 include an MRW-style block with a firmware ID), and every unclaimed byte.

The maker-note bisection (ILCE-7M4) found 0xb001 as the one maker-note tag LibRaw needs. The
newer bodies failed raw_visible and rendered only until the tile claim and that tag were fixed.

Bisection (`ddmin` over the non-structural tags of the raw IFD, IFD0 and Exif of the four
bodies): the decoder needs IFD0 tag 0xc634 (the SR2Private table), raw-IFD tags 0x7010 and
0xc61d, and, inside the SR2 sub-IFD, only 0x7313 (white balance). Black level (0x7310) and
white balance (0x7313) are also kept in the raw IFD.

SR2Private (tag 0xc634): the sub-IFD is encrypted with the published Sony keystream. The key
is stored in the file (tag 0x7221) and is the same constant (1144201745) on all four bodies, so
it is not a serial number or a shutter count. Decrypted, the sub-IFD holds numeric calibration
data only: no ASCII entries were found on any body. The cleaner keeps the block, zeroes every
sub-IFD tag except 0x7313 and re-encrypts it.

Kept: make, model, orientation and the image structure; the raw strip; the raw-IFD tags above;
the SR2 block as structure: the three SR2Private entries that locate and decrypt the sub-IFD
(0x7200, 0x7201, 0x7221) and a sub-IFD holding only white balance (0x7313). Dropped and zeroed
from the SR2Private table: 0x7202, 0x7220, 0x7240, 0x7241, 0x7242, 0x7250 (on the A900 this is
an MRW-style block with the firmware ID and camera settings) and 0x7251. The LibRaw gate passed
with all of these zeroed, so none of them is needed. Zeroed: the software string, the Exif date and other Exif tags, the
Sony maker note (the pointer stays, its bytes are zeroed), the GPS block, IFD1 and every
unclaimed byte; the tail is cut. Dangling-looking pointers are intentional: the maker-note
pointer keeps pointing at zeroed bytes.

Tests: `TestARW*` (canaries in software, Exif date, maker note, GPS, a gap, the tail, a raw-IFD
string and an encrypted SR2 string; decoding entries and white balance kept; refusal of an
unlisted body; idempotence; hostile offsets; mutation sweep). `FuzzARW` ran three fresh 60 s
passes after one fix (a zero-entry SR2 sub-IFD is valid; the first run found it).

## Other makers: decisions (refused)

Each maker below was tried on one real sample (raw.pixls.us, the CC0 index; per-file
licence not separately checked; samples not committed). None is cleaned. The current
cleaner refuses each one, and the reason is the one shown.

| Maker and format | Sample (SHA-256 prefix) | Current result and reason |
|---|---|---|
| Panasonic RW2 | `DMC-GH4 P1010607.RW2` (3764eb2f) | refused: Panasonic RW2 raw file (magic IIU). Not analysed. |
| Olympus ORF | `E-10 P7198607.ORF` (2bfdade7) | refused: Olympus ORF raw file. The big-endian header MMOR was missed before and is now recognised. Not analysed. |
| Pentax PEF | `K-5 II s _JAK3781.PEF` (e579e736) | refused: sensor (CFA) raw file. The reason was the JPEG strip before; the camera check now comes first. Not analysed. |
| Fujifilm RAF | `X100 DSCF1676.RAF` (1f4aea4f) | refused: Fujifilm RAF raw file (magic FUJIFILMCCD-RAW). It had no detector before. Not analysed. |
| Nikon NRW | `Coolpix P7000 RAW_NIKON_P7000.NRW` (09165ec1) | refused: sensor (CFA) raw file. The NEF reason is assumed, not tested: Nikon's serial number and shutter count are the white-balance key on the D200 and D2Xs (see the NEF section). |

Reasons in one line each: Nikon NEF is refused because its serial number and shutter count
decode the white balance; NRW is refused on that assumption. Canon CR3 is cleaned for seven bodies (above). The others are refused because they have not been analysed,
so no safe set of kept fields is known. Sony ARW is cleaned for the twenty bodies above. Raw makers cleaned: DNG, CR2, Sony ARW (twenty bodies) and Canon CR3 (seven bodies).

## Fujifilm RAF (not cleaned yet: layout analysis)

RAF is refused by the cleaner until its layout is tested. This section records the layout seen
in eight sample bodies, from raw.pixls.us (CC0), and the planned decisions. No cleaner, attack
script or LibRaw gate run exists yet for RAF.

Samples (SHA-256): X-H1 compressed and uncompressed, X-S10 compressed, lossless-compressed and
uncompressed, X-T3, X-E2, X-A2.

Fixed header (bytes 0-84, the same on all eight): magic `FUJIFILMCCD-RAW ` (0-16), format
version `0201` (16-20), camera id (20-28, for example `FF159506` on the X-S10), camera string
(28-60, for example `X-S10`), directory version (60-64: 0100, 0101 or 0300), bytes 64-84 zero.

Offsets (big-endian u32, bytes 84-116): 84 JPEG offset (0x94 on all eight), 88 JPEG length,
92 CFA header offset, 96 CFA header length, 100 CFA data offset, 104 CFA data length, 108
compression flag (0 uncompressed; 2 or 3 on the compressed and lossless-compressed bodies), 112
CFA data length repeated, 116 zero.

Embedded JPEG: starts `FF D8 FF E1` (an Exif APP1 segment). Its Exif and maker note are not
analysed yet.

CFA header: a u32 record count, then records of u16 tag, u16 length and the data. Tags seen on
the X-T3 and X-S10: 0100, 0110, 0111, 0112, 0113, 0115, 0130, 0131, 0141, 9650, (9651 on the
X-S10 compressed), 0x1010201 and c000 (about 22 KB, holds a WRTS block). The data of c000 and
the meanings of the small records are not known.

CFA data: a little-endian TIFF (`II*\0`, IFD at 8) whose strips are the raw data.

Planned decisions (not yet tested): header fields 0-64 and the zero run 64-84 are checked
against the eight samples and kept as constants; Camera id and string are kept (LibRaw
identity); the JPEG is cleaned by the JPEG rules (Exif and maker note by allow list); the CFA
header records are kept only where a tag is named above and the value matches the eight
samples, otherwise zeroed and counted; c000 is refused until its layout is known; the CFA data
TIFF is cleaned by the TIFF rules with its strips claimed. Any byte not claimed is zeroed and
counted.

## Limits

- TIFF strip and tile compressed slack: a documented limit, not done.
- CR2 zeroed maker-note fields are proven with LibRaw only; darktable was not checked.
  Exposure, ISO, lens and self-timer values are zeroed, so a reader of the file cannot
  recover them from the maker note.
- Canon maker notes outside the allow-list are removed. A Canon body that needs another
  entry to decode would show as a gate difference and would have to be added.
- The Fujifilm DNG rendered output cannot be proved with this LibRaw.
- NEF is refused. Lifting that needs a Nikon maker-note cleaner that keeps the serial
  and shutter count as decoder inputs, or LibRaw support for High Efficiency files.

## Reproduce

    cd <repository root>
    GOMAXPROCS=2 go build -o mediaclean ./cmd/mediaclean
    ./mediaclean FILE.dng                      # writes FILE.cleaned.dng
    python3 -I scripts/gates/dng_libraw.py FILE.dng FILE.cleaned.dng   # needs rawpy and numpy
    GOMAXPROCS=2 go test -count=1 ./clean
    scripts/verify.sh quick
