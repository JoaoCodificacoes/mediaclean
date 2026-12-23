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
