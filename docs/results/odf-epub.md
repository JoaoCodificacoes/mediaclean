# OpenDocument and EPUB results

Family: OpenDocument (ODT, ODS, ODP, ODG and the templates OTT, OTS, OTP, OTG) and EPUB 2 and 3.
Other OpenDocument types (chart, formula, database, image, master document, web page) are refused
as unsupported. OOXML and iWork packages stay refused in the plain ZIP cleaner.

## Per-format table

Real: files from public sources (rows below). Generated: files this package built (none for ODF).
Refused and not checked are counted apart from passes.

| Format | Inputs | Real pass | Refused | Not checked | Content gate |
|---|---|---|---|---|---|
| ODF (ODT, ODS, ODP, ODG, templates) | 35 | 32 | 3 | 0 | LibreOffice renders both files: page count, extracted text and per-page pixels all identical, 32 of 32 |
| EPUB 2 and 3 | 49 (4 real, 45 real content in a container we packed) | 47 | 2 | 0 | Spine documents in reading order: text and links identical; spine images by decoded pixels; epubcheck errors not higher, 47 of 47 |

The 45 EPUB 3 samples come from the IDPF sample trees. Each unpacked tree was packed into an
`.epub` with a stored `mimetype` first (a generated container, real content), so they are counted
as real content and generated container. The 4 Project Gutenberg books are real `.epub` files.

The 35 ODF inputs come from three test-data packages (odfpy 1.4.1, ezodf 0.3.2, pyexcel-ods3 0.6.1),
which contain 36 ODF/OT files in total. One input was not run in the gate; the difference was not
investigated in this pass and is recorded here as an open item.

## Refusals and why

| File | Reason |
|---|---|
| ODF `api-for-odfpy.odt` | A header or footer field (`text:modification-date`) shows a metadata value that cleaning removes. Refused rather than changing what the page shows. |
| ODF `emb_spreadsheet.odp` | An object replacement image in `ObjectReplacements/` is a format this package does not clean (no known signature). A picture that cannot be cleaned refuses the document. |
| ODF `nasty.odt` | Its DOCTYPE declares an entity that the content uses. Entities are never expanded, so the reference is malformed. |
| EPUB `idpf-WCAG.epub` | Two package documents. This cleaner handles one. |
| EPUB `idpf-cc-shared-culture.epub` | Contains a WebM video, which this package does not clean. |

## What the cleaners remove, keep and refuse

ODF (`clean/odf.go`, `clean/odf_xml.go`)
- Removed: thumbnails, `manifest.rdf` and other RDF, `VersionList.xml`, `layout-cache`, UI configuration
  (`Configurations2`), signatures (`META-INF/documentsignatures.xml`), unlisted members, zip times,
  extra fields and comments, the bytes after the end record and the archive comment. Metadata:
  author, dates, editing history, generator, keywords, subject, description, user-defined fields.
  Settings: printer name and setup, the saved view, any setting holding a file path. Revision
  identifiers (`rsid` attributes). The manifest is rebuilt from the members that remain.
- Anonymised, kept text: annotation (comment) and tracked-change authors and dates. The placeholder
  values are `Anonymous` and `2000-01-01T00:00:00`. A second clean reports nothing.
- Kept and listed: `dc:title` and `dc:language`; macros in `Basic/` and `Scripts/` (removed with
  RemoveHiddenContent); speaker notes, office scripts and event bindings (kept unless
  RemoveHiddenContent); user-field declarations.
- With RemoveHiddenContent: annotations, tracked changes (the whole tracked-change block, deleted and
  inserted text alike), speaker notes, macros and event bindings are removed. Without it, tracked
  changes stay with their text, anonymised, and are listed as kept.
- Refused: encrypted manifest entries, a `mimetype` that is not first and stored, an OpenDocument
  type outside the eight supported, a picture that cannot be cleaned, an unlisted-kind member that is
  listed in the manifest, a field that shows a removed metadata property, nesting deeper than 256,
  and any entity reference the parser does not define.

EPUB (`clean/epub.go`)
- The package document keeps the identifier (replaced), `dc:title`, `dc:language`, the modified
  date (fixed to `2000-01-01T00:00:00Z`), manifest, spine, guide and the cover reference. Everything
  else in the metadata is removed and listed (creators, dates, subjects, descriptions, publishers,
  rights, Calibre and Sigil tags, other identifiers, links).
- The identifier is `urn:mediaclean:anonymous` everywhere: OPF, the NCX `dtb:uid`, the key of
  obfuscated fonts. The identifier's `opf:scheme` is removed with it.
- Obfuscated fonts (IDPF scheme) are re-keyed. The old key is found by checking that each font
  de-obfuscates to a known font signature. The book is refused when no candidate works.
- NCX: `docAuthor` and `navInfo` removed, `dtb:uid` replaced, other `dtb:*` kept.
- XHTML: comments, processing instructions and DOCTYPE removed; a DOCTYPE is replaced with
  `<!DOCTYPE html>`. Head `meta` naming an author, generator or date removed.
- CSS: comments removed outside string literals.
- Images, audio and video: cleaned as files of their own; a failure refuses the book.
- Scripts (`text/javascript`, `application/javascript`) and WebVTT captions: kept byte for byte and
  listed as Kept.
- Fonts: kept byte for byte and listed as Kept (their name tables are not cleaned).
- Refused: `rights.xml`, any encryption other than the IDPF font scheme, two or more package
  documents, a manifest item missing from the archive, a media type this cleaner does not handle,
  an obfuscated font whose key cannot be found.

XML (shared by both)
- A tree parser with the decoder's entity table empty: only the five predefined entities and
  character references are decoded. Nothing is fetched. Nesting is limited to 256, and a part may
  hold 100,000 nodes. A declared non-UTF-8 encoding is refused.
- Names and attribute order are written back as parsed, so text and links are unchanged.

## Content gates

ODF: `scripts/gates/odf_content.py ORIGINAL CLEANED`. LibreOffice converts each file with its own
profile and a timeout. Compared: page count (pdfinfo), extracted text (pdftotext, whitespace
normalised) and a SHA-256 of each page rendered at 60 dpi.

EPUB: `scripts/gates/epub_content.py ORIGINAL CLEANED`. The spine is read in reading order with
xml.etree (no DTD fetch, no entity expansion). For each spine document, compared: visible text
(whitespace normalised) and the list of links (`a`, `link`, `img`, `image`, `source`, `use`) with
resolved targets. Spine images are compared by decoded pixels. epubcheck 4.2.6 runs on both files;
the cleaned file may not have more fatals and errors.

Exclusion, stated plainly: in SVG spine documents the existing SVG cleaner removes `<title>` and
`<desc>` (metadata by design) and minifies `<style>` text. The gate leaves those three elements out
of the text comparison and reports nothing about them. The SVG-in-spine samples therefore pass on
everything except those elements. This is a known difference, not a clean bill for SVG text.

## Mutations

The 13 mutations added for this family, run with `GOMAXPROCS=2` and `go test ./clean`, are each
caught by a named test:

| Mutation | Caught by |
|---|---|
| ODF XML comments kept | TestODFPlantedMetadataRemoved, TestODFPlantedHiddenRemoved, TestEPUBPlantedRemoved |
| ODF author anonymising disabled | TestODFPlantedMetadataRemoved |
| ODF revision identifiers kept | TestODFPlantedMetadataRemoved, TestODFPlantedHiddenRemoved |
| ODF printer settings kept | TestODFPlantedMetadataRemoved, TestODFPlantedHiddenRemoved |
| ODF manifest not rebuilt | TestODFPackageStructure |
| ODF unlisted member kept | TestODFPlantedMetadataRemoved and five others |
| ODF thumbnail kept | TestODFPlantedMetadataRemoved and five others |
| ODF encrypted manifest accepted | TestODFEncryptedRefused |
| XML nesting limit removed | TestODFDeepNestingRefused |
| EPUB identifier not replaced | TestEPUBPlantedRemoved, TestEPUBIdempotent |
| EPUB font re-keying skipped | TestEPUBObfuscatedFontRekeyed |
| EPUB CSS comments kept | TestEPUBPlantedRemoved, TestStripCSSComments |
| EPUB rights.xml accepted | TestEPUBDRMRefused |

The full `scripts/gates/mutate.py` was not run in this pass, only these 13. Existing mutations for
other families were not rerun.

## Tests, canaries and fuzzing

- Canary `CANARY7731` is planted in: ODF `meta.xml` (initial creator, creator, generator, subject,
  keyword, user-defined), `content.xml` (tracked-change author, annotation author, `rsid`, an XML
  comment), `settings.xml` (cursor, printer name and setup, a file path), `Thumbnails`, `Basic`,
  `Configurations2`, `VersionList.xml`, `manifest.rdf`, `documentsignatures.xml`, `layout-cache`, an
  unlisted member. EPUB:
  OPF (identifier, creator, contributor, publisher, date, description, subject, rights, Calibre and
  Sigil meta, a collection), NCX (`docAuthor`, `navInfo`, head meta), XHTML (head meta, comment,
  processing instruction, DOCTYPE), CSS comments, `com.apple` display options, signatures, the
  iTunes plist, an unlisted member, the picture text chunk, the archive comment and bytes after the
  end record. Checked raw and inside every member.
- Hostile: packages cut at every 97th byte, and 400 bit flips per package (half in the first 128
  bytes). An inflate bomb (8 MiB of spaces against a 1 MiB limit) refuses with a limit error.
- Fuzz, 60 seconds each with two workers: `FuzzODFXML` (parse, write, parse again: same bytes),
  `FuzzODF` and `FuzzEPUB` (refusal is typed, output cleans to itself with no change). The hostile
  run found a panic in package detection, fixed in `clean/detect.go` before the final fuzz runs.
- Idempotence: `Clean(Clean(x)) == Clean(x)` and the second report removes nothing, tested for
  ODF and EPUB in both option modes.

## Exiftool comparison

Sensitive-looking tags read by exiftool (filesystem times excluded):

| Set | Files | Before | After | What remains |
|---|---|---|---|---|
| ODF | 32 | 145 | 5 | `dc:title` and `dc:language`, kept by design |
| EPUB | 47 | 445 | 236 | the placeholder identifier, `dc:title`, `dc:language`, guide reference titles, language variants of titles |

## Known limits and what is not done

- ODF hidden content: sheets, slides and text that are hidden by a style are not removed under
  RemoveHiddenContent. Only annotations, tracked changes, speaker notes, macros and event bindings are.
- ODF user-field declarations (`text:user-field-decl`) and their values are kept and listed.
- ODF embedded objects are cleaned one level deep (`Object N/`); nested objects are not inspected
  beyond that.
- EPUB: every cleaned book carries the same identifier. Reader or library software that keys on
  the identifier may treat cleaned books as one book.
- EPUB fonts keep their name tables, which can hold copyright and designer strings.
- EPUB scripts and captions are kept without cleaning, as listed Kept findings.
- EPUB: only one package document per book.
- XML: a DTD-based entity beyond the predefined ones refuses the part; a non-UTF-8 declared
  encoding is refused (reported as malformed).
- The SVG gate exclusion described above.
- Not obtained: LibreOffice core test documents, ODF Toolkit test documents, and Standard Ebooks.
  The ODF corpus has no large word-processor documents made by LibreOffice itself.
- mat2 was not run: its pycairo dependency fails to import on the build machine, so mat2 gives no
  result. Exiftool was used instead.
- epubcheck 4.2.6 was run with `--mode exp` on the original and cleaned file.

## Corpus rows

Hashes are of the files as downloaded. Licence was not
recorded for these downloads; treat them as used for testing only.

| URL | SHA-256 | Size (bytes) | Note |
|---|---|---|---|
| https://www.gutenberg.org/ebooks/11.epub.noimages | 625ab7b2388bfdc2252f4154a03469258788c77caa62aeb9727e08d4c55800fa | 136759 | Project Gutenberg |
| https://www.gutenberg.org/ebooks/1342.epub.noimages | cb0d439ee71c4a14f18249759ad5bf1f753b201a298ccb0b10b53536bf5818b6 | 609131 | Project Gutenberg |
| https://www.gutenberg.org/ebooks/2701.epub.noimages | 7d985ed9126b58766bbf1f43816a4ef79e65f80b815384020e153f1995d47074 | 722877 | Project Gutenberg |
| https://www.gutenberg.org/ebooks/84.epub.noimages | 4af39abf2fce568360b493c01d3d1a1be8cdf01ab2d819cac58c32b9320af4d6 | 294205 | Project Gutenberg |
| https://github.com/IDPF/epub3-samples/archive/refs/heads/master.zip | f67b0fcde2797edeba9dc217d74eb6bbcba15a5572de2eb1f2ab245d10510a80 | 200597812 | IDPF samples; 45 trees packed into .epub here |
| PyPI sdist ezodf-0.3.2.tar.gz | 000da534f689c6d55297a08f9e2ed7eada9810d194d31d164388162fb391122d | not recorded | ODF test data |
| PyPI sdist odfpy-1.4.1.tar.gz | db766a6e59c5103212f3cc92ec8dd50a0f3a02790233ed0b52148b70d3c438ec | not recorded | ODF test examples |
| PyPI sdist pyexcel-ods3-0.6.1.tar.gz | 53740fc9bc6e91e43cdc0ee4f557bb3b252d8493d34f2c11d26a93c53cfebc2e | not recorded | ODS fixtures |

## Reproduce

```sh
go test -count=1 ./clean -run 'ODF|EPUB|Hostile|StripCSS|Bomb'
GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzODFXML$' -fuzztime=60s ./clean
GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzODF$' -fuzztime=60s ./clean
GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzEPUB$' -fuzztime=60s ./clean
go build -o /tmp/mediaclean ./cmd/mediaclean && /tmp/mediaclean FILE.odt FILE.epub
python3 -I scripts/gates/odf_content.py ORIGINAL.odt CLEANED.odt
python3 -I scripts/gates/epub_content.py ORIGINAL.epub CLEANED.epub
scripts/verify.sh quick
```
