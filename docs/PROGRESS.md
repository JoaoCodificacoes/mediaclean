# Progress

Owner-facing status for the clean package work. Updated after each step. The format list and
the refusals are in the README; the per-format evidence is in docs/results/.

## Now

- JPEG XL: frames are walked to the end of the codestream, so trailing bytes are found and
  removed, and lossy, progressive, DC, reference, patch and animated files are accepted. Result:
  docs/results/jpegxl.md. Fix on family/archives-text (93b16e5, partial-frame blend source) is
  not yet on main.
- Versions with result files: v0.2 (docs/results/v0.2.0.md), v0.3 plain ZIP (docs/results/v0.3.0.md),
  ZIP64 (docs/results/zip64.md). The owner publishes tags and releases.
- Java package: results in docs/results/java.md; waiting for the owner's decision. Not changed here.

## Next

- Still in progress, refused until their own result file exists: Office (OOXML), OpenDocument,
  EPUB, WMV and WMA (ASF), raw ADTS AAC, rare audio (APE, WavPack, Musepack, OptimFROG, TAK), and
  the other RAW makers (ORF, PEF, SRW, RAF).
- Not done: bz2 and xz in TAR; PDF items listed under Not done in docs/results/pdf.md.
- No scheduled corpus workflow yet (plan item).
