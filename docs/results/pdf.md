# PDF cleaner: results

Branch `family/pdf`. Package `clean` (`clean/pdf_*.go`), CLI `mediaclean` (`FormatPDF`).

## Formats

| Input | Result |
|---|---|
| Classic xref, xref streams, object streams, hybrid files (XRefStm), incremental updates, linearised files | Cleaned: complete rewrite from reachable objects, classic xref output |
| Encrypted (any, including empty user password) | Refused, `ErrEncrypted` |
| JPEG 2000 (JPX) image streams | Refused, `ErrUnsupported` |
| Content filters other than Flate, LZW, ASCII85, ASCIIHex, RunLength, Crypt | Refused, `ErrUnsupported` |
| `RemoveHiddenContent` on a file with AcroForm or hidden OCG layers | Refused, `ErrUnsupported` |
| `DropColorProfile` on a file with a colour profile | Refused, `ErrUnsupported` (colour spaces refer to profiles by object) |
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

| Set | Files | PASS | REFUSED | NOT CHECKED | FAIL |
|---|---|---|---|---|---|
| Real | 21 | 0 | 1 (bug1020226: no catalogue) | 20 | 0 |
| Generated | 8 | 0 | 1 (rl-encrypted: encrypted) | 7 | 0 |
| qpdf variants | 11 | 0 | 2 (encrypted) | 9 | 0 |

Every NOT CHECKED entry is for one reason only: mat2 cannot run on this machine (`cairo._cairo` and `gi` bindings missing for the installed Python). Those files pass every other gate. PASS is 0 only because mat2 is a required gate and cannot be reported as passed.

## Content gate

`python3 -I scripts/gates/pdf_corpus.py DIR MEDIACLEAN_BINARY` cleans each file in a fresh temporary directory and checks the output:

- `qpdf --check`: no syntax or stream errors (source rejected by qpdf gives NOT CHECKED).
- Page count equal (`pdfinfo`).
- `pdftotext` output identical.
- `pdftoppm -r 36` pixels identical (up to 12 pages, else pages 1-5 and last).
- `exiftool`: none of Author, Creator, Producer, dates, Title, Subject, Keywords, Trapped, PTEX.Fullbanner, Metadata or XMP tags remain.
- qdf leak check: `qpdf --qdf --stream-data=uncompress` of the output, searched for the source's personal-data values. Values also in the source's visible text are not counted.
- mat2 `--show`: NOT CHECKED when mat2 cannot run; FAIL when it reports metadata.
- Second clean is byte-identical.

The gate's self-test (`scripts/verify.sh quick`) passes 15 of 15 cases.

## Tests and mutations

- `go test ./clean -run PDF`: passes. Covers about 50 planted canary cases (CANARY7731 in Info, XMP, trailer ID, PieceInfo, thumbnails, LastModified, embedded files, JS/actions, Launch/URI/GoToR, annotations, form values, OCGs, structure, page labels, outlines, comments, unreferenced objects, earlier revisions, bytes outside the file, DCT metadata, fonts, marked-content lists, output intents and ICC, signatures), plus encrypted refusal, idempotence, determinism, object streams, hybrid files, truncation and bit flips, hostile bounds, flate-bomb limit, aggregate decompression budget, content tokens, filters and lexer values.
- Mutations (`MUTATE_ONLY=PDF python3 -I scripts/gates/mutate.py`): 8 of 8 CAUGHT: XMP not dropped, earlier revision overrides newer object, content property-list count dropped, annotation author kept, JavaScript action kept, local URI kept, decompression budget not charged, content comments not removed.
- `scripts/verify.sh quick`: exit 0 (gofmt, vet, race tests for all three packages, gate self-test).
- `FuzzPDF` for 60 s with GOMAXPROCS=2: no crash and no failing input. Throughput was low (9 executions in 60 s) while the machine's load average was about 20 from other jobs. Replaying the last input took 28 µs, and 300 random mutants of the seeds took at most 31 ms. This is not a confirmed hang; the rate was not re-measured on an idle machine.

## Decisions

- Encrypted PDFs are refused, including empty-user-password files. Decryption is out of scope for this version.
- The whole file is rewritten from reachable objects. Object numbers are reassigned in discovery order. The trailer ID is a content-derived hash, and the input ID is reported only when it differs.
- Links (http/https URIs) stay. Local-path URIs, Launch, GoToR, JavaScript and SubmitForm actions are dropped.
- Annotations FileAttachment, Sound, Movie, Screen, 3D and RichMedia are dropped. Signatures and XFA forms are dropped and reported.
- Annotation text, form values, OCG names, outline titles, page labels, output intent strings and structure ActualText are kept by policy and listed under Kept.
- DCT images go through the existing JPEG cleaner. Non-DCT image filters are copied unchanged and listed.

## Known leaks and limits

- Embedded font programs are copied. Their names and notice text are kept and listed.
- Content streams: only comments are removed. Inline marked-content property lists and ActualText are kept and listed.
- ICC profile description text is kept; scrubICC removes cprt, dmnd and dmdd.
- Annotation Contents, form values, OCG names and structure text are kept by policy (see above) and may contain personal data.
- `DropColorProfile` is refused for PDF rather than honoured.
- `RemoveHiddenContent` refuses files with forms or hidden layers instead of removing them.
- JPX images and other content filters are refused.
- mat2 is not run; its verdict is NOT CHECKED on this machine.

## Not done

- Removing hidden layers and form widgets under `RemoveHiddenContent`.
- JPEG 2000 support.
- Decryption of encrypted PDFs.
- Re-measured fuzz throughput on an idle machine.
- mat2 gate on a machine where it runs.

## Reproduce

```
go test -count=1 ./clean -run PDF
MUTATE_ONLY=PDF python3 -I scripts/gates/mutate.py
python3 -I scripts/gates/pdf_corpus.py /path/to/pdf-corpus /path/to/mediaclean
```
