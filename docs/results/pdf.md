# PDF cleaner: results

Branch `family/pdf`. Package `clean` (`clean/pdf_*.go`, `clean/jpeg.go` and `clean/job.go` for the image path), CLI `mediaclean` (`FormatPDF`).

## Formats

| Input | Result |
|---|---|
| Classic xref, xref streams, object streams, hybrid files (XRefStm), incremental updates, linearised | Cleaned: complete rewrite from reachable objects, classic xref output |
| Encrypted (any, including empty user password) | Refused, `ErrEncrypted` |
| JPEG 2000 (JPX) image streams | Refused, `ErrUnsupported`. Accepted limit: one JPX image refuses the whole file |
| Inline JPEG images in a content stream | Refused, `ErrUnsupported`: their EXIF block is in the data, and inline images are not cleaned |
| Content filters other than Flate, LZW, ASCII85, ASCIIHex, RunLength, Crypt | Refused, `ErrUnsupported` |
| `RemoveHiddenContent` on a file with AcroForm or hidden OCG layers | Refused, `ErrUnsupported` (see Decisions: not implemented) |
| `DropColorProfile` on a file with a colour profile | Refused, `ErrUnsupported` (colour spaces refer to profiles by object) |
| Unparseable ICC profile | Replaced by its `/Alternate` device space when the Alternate matches `/N` (viewers draw with it, so the rendering is the same); otherwise refused, `ErrMalformed` |
| Files with no document catalogue | Refused, `ErrMalformed` |

## Corpus

Corpus files are kept in the scratchpad and not redistributed. Licences are per-file and were not recorded individually; they are public test and government documents from their named sources.

| File | Source | Bytes | SHA-256 |
|---|---|---|---|
| arxiv-1706.03762.pdf | arXiv | 2215244 | bdfaa68d8984f0dc02beaca527b76f207d99b666d31d1da728ee0728182df697 |
| arxiv-1810.04805.pdf | arXiv | 775166 | 5692a5514787a8c6727b4ff3b726a3385798bc68e12138d1d4af83947e2acf6e |
| arxiv-2005.14165.pdf | arXiv | 6768044 | 97fd272f1fdfc18677462d0292f5fbf26ca86b4d1b485c2dba03269b643a0e83 |
| irs-f1040.pdf | irs.gov | 279773 | b9c7d6f6027374fdd5dc4688bd9c8b1098084fabe719910aa2607c8e897ee2ef |
| irs-fw4.pdf | irs.gov | 230832 | 46313fcddfb5c3f0d842c79f9a511e1aa61f5c561f02f7f29ed8e55aa43c269f |
| irs-fw9.pdf | irs.gov | 140815 | 2d420cbb4123dcf1fb82595b2359cfbb5d81f00b9df9d359fcc7af361d093f53 |
| pdfjs-ArabicCIDTrueType.pdf | pdf.js test set | 39370 | 1cad1de912ba29f89a6d8b08bc5b0f84382874ffedab2c8f9e05ef608c265bb1 |
| pdfjs-TrueType_without_cmap.pdf | pdf.js test set | 3989 | 3e111eef52ce9c0d0b1da043290df4b49a5670c89891fcb3db6962edb12e35aa |
| pdfjs-alphatrans.pdf | pdf.js test set | 16910 | 234c0ab8e9458f4d17133b08d2b66170eeb92be2a80e1508aa5117a2bf568f63 |
| pdfjs-annotation-highlight.pdf | pdf.js test set | 92397 | 72b6387356ccfdfb95a0a5eff5e1ceb9b7667019807d7b04abaf64dad7ea143a |
| pdfjs-annotation-link-text-popup.pdf | pdf.js test set | 98997 | 06917202feda6b6bb8b57b048655f946f749bdff5a8bfcb35eb0116f38910312 |
| pdfjs-annotation-text-widget.pdf | pdf.js test set | 93171 | 9f091ceb368ad0406094efaa6c50d5033735ee52f383e0973dc53a7467089d7c |
| pdfjs-arial_unicode_ab_cidfont.pdf | pdf.js test set | 13110 | 049a4330710d8470896061acf7ee486735e94cef2769f6cc13fec3cb13bb65aa |
| pdfjs-asciihexdecode.pdf | pdf.js test set | 743 | 17cc92aa58ec48f75b01c6b6e7f8c8bade0a36f7295d0f833a16bafae854dc79 |
| pdfjs-bug1020226.pdf | pdf.js test set | 184 | 50e91d373aa313537972519c65b050f8d4d5bd996859fa20756432c2029c3ff6 |
| pdfjs-cmykjpeg.pdf | pdf.js test set | 374080 | 659d6b19912f63db988b0b26b9bde0e6d8100667ef162051a4a84ea8e5b90272 |
| pdfjs-devicen.pdf | pdf.js test set | 15751 | 1fbaf094e1c714513aea19258e74269b6b5365ea769e288a8e142773f6cf2b94 |
| pdfjs-issue6068.pdf | pdf.js test set | 432895 | 7cfdedacb3caadfe7b3a3bb92c58231f9380cfebda9f3922fcb0eb9eaea3b56b |
| pdfjs-issue9262_reduced.pdf | pdf.js test set | 5536057 | d05dc91e7ab4dc33bfc7a383afbfa1512b69231c75f1f12247dd26d71d6b697f |
| pdfjs-rotation.pdf | pdf.js test set | 6605 | 5087c2afe763d145537d652bb3bc6c321ace3a267b2679ae2c178add3ba7f1d9 |
| pdfjs-tracemonkey.pdf | pdf.js test set | 1016315 | 3662ff519e485810520552bf301d8c3b2b917fd2f83303f4965d7abed367e113 |

Generated set (reportlab, pillow, imagemagick, libreoffice; 8 files) and qpdf variants (linearised, object streams, uncompressed, two encrypted; 11 files) are regenerated from the scratchpad by the producer tools listed in the gate script.

## Gate results (final run)

Required gates and mat2 are reported separately. A required PASS does not depend on mat2.

| Set | Files | Required PASS | Required REFUSED | Required FAIL | mat2 |
|---|---|---|---|---|---|
| Real | 21 | 20 | 1 (bug1020226: no catalogue) | 0 | NOT CHECKED 21 |
| Generated | 8 | 7 | 1 (rl-encrypted: encrypted) | 0 | NOT CHECKED 8 |
| qpdf variants | 11 | 9 | 2 (encrypted) | 0 | NOT CHECKED 11 |
| Five files with embedded JPEGs (adversarial, from `adv/pdf/pdfreal`) | 5 | 5 | 0 | 0 | NOT CHECKED 5 |

mat2 is NOT CHECKED for every file: mat2 cannot run on this machine (`cairo._cairo` and `gi` bindings missing for the installed Python). It is not counted as a pass.

The previous comparison ignored colour (alpha only) and discarded renderer stderr; on the adversarial `all.pdf` output, where every JPEG had been rewritten as Flate, it reported the pages identical (measured: no alpha difference, a clear RGB difference). The corrected gate reports those files FAIL. Once the allow-list was in place, the gate reported 3 real and 3 qpdf files as FAIL; the key tables were then corrected, and the final run is the one below.

## Content gate

`python3 -I scripts/gates/pdf_corpus.py DIR MEDIACLEAN_BINARY` cleans each file in a fresh temporary directory and checks the output:

Required gates:
- `qpdf --check`: no errors and no warnings.
- Page count equal (`pdfinfo`).
- `pdftotext` output identical, and no new pdftotext error lines.
- `pdftoppm` at 72 dpi: RGB pixels identical on every page (all pages up to 12, else pages 1-5 and the last), and no renderer error line on the output that the source does not have. Errors are compared, not ignored.
- `exiftool` denies personal tags (Author, Creator, Producer, dates, Title, Subject, Keywords, Trapped, PTEX.Fullbanner, Metadata, XMP*).
- qdf leak check: `qpdf --qdf --stream-data=uncompress` of the output, searched for the source's metadata values not also in visible text.
- A second clean is byte-identical.

Optional gate, reported separately: `mat2 --show` (NOT CHECKED when mat2 cannot run).

Self-test: `python3 -I scripts/gates/pdf_corpus.py --selftest` (run by `scripts/verify.sh quick`). It includes the exact defect (a JPEG written under FlateDecode, and under a `[/FlateDecode /DCTDecode]` chain), an identical copy that must pass, a colour change in the red channel only (an RGBA alpha-only comparison missed this), and a renderer error that only the output has. The first gate on RGBA images compared alpha only, so it reported opaque pages as identical whatever their colour; that is fixed and covered by the self-test.

## Tests and mutations

- `go test ./clean -run PDF`: passes. Covers the planted-canary table, encryption, idempotence, determinism, object streams, hybrid files, truncation, hostile bounds, flate bomb, aggregate decompression budget, content tokens, filters, lexer values, the image path (DCT, orientation, filter chains, ColorTransform, CMYK with Adobe marker, SMask, inline refusal, ICC fallback).
- `TestPDFEveryDictionaryDropsUnlistedKeys`: a document with every dictionary type (catalog, pages, page, resources and each map, fonts and descriptors, CID fonts, encodings, CMaps, images, forms, groups, patterns, shadings, functions, ExtGState and soft masks, ICC and lookup colour spaces, annotations of several subtypes, widgets and fields, actions, outlines, optional content, structure tree, name trees, page labels, decode parameters, marked-content properties, page content with inline property lists). Each dictionary has an unlisted key whose value is the canary. No canary may survive.
- `TestPDFListedKeysAreKept`: the listed keys stay (contents, RC, TU, DV, Title, ActualText, Alt, Lang, MCID), and unlisted keys (Subj, SE, Creator, SigFlags, names of fonts and images) do not.
- `FuzzPDF` seeds include the all-types document and the image documents.
- Mutations (`MUTATE_ONLY=PDF python3 -I scripts/gates/mutate.py`): 13 of 13 CAUGHT. The list covers the allow-list accepting every key, map value types, earlier revisions, content property-list counting, local URIs, the decompression budget, comment removal, EXIF orientation kept, the image filter rewritten as Flate, ColorTransform dropped, inline JPEG not refused, ICC fallback disabled, and a JavaScript key kept inside an action. One further mutation on the annotation author rule was removed: the rule is in two layers (an explicit drop and the allow-list), so breaking one layer is not caught by any test. Both layers are kept.
- `FuzzPDF` for 60 s with GOMAXPROCS=2 and seeds with every dictionary type: 10,861 executions, no crash, no failing input.
- `scripts/verify.sh quick`: exit 0 (gofmt, go vet, race tests for all three packages, the gate self-test and the PDF self-test at 6 of 6).

## Decisions

- Encrypted PDFs are refused, including empty-user-password files. Decryption is out of scope for this version.
- The whole file is rewritten from reachable objects. Object numbers are reassigned in discovery order. The trailer ID is a content-derived hash; the input ID is reported only when it differs.
- Keys are allow-listed per dictionary type (`clean/pdf_schema.go`). The key lists follow the PDF 2.0 tables for each type, restricted to what rendering and accessibility need. A key not listed is dropped and reported; a value with a type the schema does not allow is dropped and reported; a dictionary with no known place (unknown `/Type`, or not reachable through a listed key) is replaced with null and reported. Map-like dictionaries (resource names, destinations) accept only the value types they can hold.
- Kept on purpose and listed under Kept: outline titles, annotation Contents and RC, form field V, DV and TU, Lang, Alt and ActualText (accessibility), marked-content MCID, ActualText, Alt, E and Lang, optional content group names, page labels, output intent strings.
- Dropped by the allow-list (reported): Subj, M, NM, CreationDate and markup author (T) on annotations; SE on outlines; Creator on optional content configurations; CreatorInfo in usage; PTEX.* and other private keys; Extensions; font and image /Name; structure element attributes (A, layout hints only); SigFlags; halftone dictionaries (HT); PZ. BC, Rotate and CIDSet are kept.
- Links (http/https URIs) stay. Local-path URIs, Launch, GoToR, JavaScript and SubmitForm actions are dropped. An action with a JavaScript key is dropped whatever its type.
- Annotations FileAttachment, Sound, Movie, Screen, 3D and RichMedia are dropped. Signatures (Sig type, ByteRange dictionaries and signature fields) are dropped and reported. XFA is dropped.
- DCT images go through the existing JPEG cleaner and stay DCTDecode. The filter chain is decoded first when the DCT filter is last (`[/FlateDecode /DCTDecode]`, `[/ASCII85Decode /DCTDecode]`). Only ColorTransform survives in DecodeParms, because it changes how the colours are read. The EXIF orientation is removed (viewers ignore it in a PDF), and the JPEG's other metadata is removed as before.
- Non-DCT image filters are copied unchanged and listed.
- Content streams: comments removed; inline property lists keep only the props keys.
- An unparseable ICC profile is replaced by its Alternate device space when the Alternate matches /N, and refused otherwise.
- RemoveHiddenContent is not implemented. It still refuses files with forms or hidden layers. Why it is not done safely yet: removing a form widget needs its appearance stream transformed into the page content (BBox, Matrix and the annotation rectangle), with the states (AS) and the parent and kid fields handled, and the form values removed; removing a hidden layer needs every use of it (content operators with /OC, XObjects, annotations, the default configuration and usage) tracked, and a layer used by another layer or a form cannot be removed without changing what is drawn. Neither is in this version.

## Known leaks and limits

- Embedded font programs are copied. Their names and notice text are kept and listed under Kept.
- ICC profile description text is kept; scrubICC removes cprt, dmnd and dmdd only.
- Annotation Contents, RC, form values, optional content group names, outline titles and structure ActualText are kept by policy (see above) and may contain personal data. They are listed.
- Dictionaries without a known place are dropped as a whole. Two untyped streams with only Filter and Length in the real corpus (irs-fw4, issue9262) are dropped this way; the gates found no text or pixel change.
- Halftone dictionaries (HT in ExtGState) are dropped: halftone screens used when printing may change.
- An array whose element is a dropped dictionary loses that element; positional array entries (for example in an Indexed colour space) could change meaning. No corpus file hit this.
- `DropColorProfile` is refused for PDF rather than honoured.
- JPX images and inline JPEG images refuse the whole file.
- mat2 is not run; its verdict is NOT CHECKED on this machine.

## Not done

- RemoveHiddenContent for forms and hidden layers (see Decisions).
- JPEG 2000 and inline JPEG images (refused).
- Decryption of encrypted PDFs.
- mat2 gate on a machine where it runs.
- Fuzz throughput on an idle machine (the 60 s run was on a shared machine).

## Reproduce

```
go test -count=1 ./clean -run PDF
python3 -I scripts/gates/pdf_corpus.py --selftest
MUTATE_ONLY=PDF python3 -I scripts/gates/mutate.py
python3 -I scripts/gates/pdf_corpus.py /path/to/pdf-corpus /path/to/mediaclean
```
