# XML and CSS (standalone files)

## What is removed, kept and refused

### XML (`clean/xml.go`)
An allow-list writer over the strict standard parser. Output keeps the namespace prefixes of the input.

| Item | Result | Finding |
|---|---|---|
| element or attribute in a metadata vocabulary (XMP, RDF, Dublin Core, Creative Commons, IPTC, Adobe EXIF/TIFF/Photoshop, Inkscape, Sodipodi, Adobe Illustrator and related) | removed with its content | KindXMP, KindIPTC or KindSoftware |
| namespace declaration of a metadata vocabulary | removed | KindXMP |
| comment | removed | KindComment |
| XML declaration | kept; a non-UTF-8 encoding is refused | |
| xml-stylesheet with a relative target | kept | Kept |
| xml-stylesheet with an external or missing target, any other processing instruction | removed | KindScript |
| DOCTYPE without an internal subset | removed | KindStructure |
| element, attribute or text of an unknown vocabulary (including no namespace) | kept as the user's data | Kept, one line per vocabulary with the count |

Refused (typed error):
- DTD with an entity declaration, an attribute default or an internal subset (ErrUnsupported);
- declared encoding other than UTF-8 or US-ASCII (ErrUnsupported);
- a root element that is a metadata element: removing it would leave no XML (ErrUnsupported);
- not well-formed, a second root element, text after the root, nesting past MaxDepth (ErrMalformed, ErrLimit).

### CSS (`clean/css.go`, standalone mode of the SVG rules in `clean/svg_css*.go`)
Standalone mode keeps ordinary rules, properties, selectors and at-rules. It removes:
- every comment, with a licence comment (`/*! */`) reported as a comment too;
- a sourceMappingURL, because it sits in a comment;
- every `@import` (KindProvenance);
- every url() or rule that names a non-local target (KindProvenance). A fragment (`url(#id)`) is kept.

Refused (typed error): a sheet with no rule block left (ErrUnsupported), so that the output still reads back as CSS; invalid UTF-8 (ErrUnsupported); a sheet the parser rejects (ErrMalformed).

Detection: XML by a strict parse of the whole document (a non-UTF-8 declaration is XML too, so it is refused with a reason). CSS only after every other format is ruled out, and only when the first token is not `<`, the text is UTF-8 and the parser accepts it.

## Gates

- **XML:** `scripts/gates/xml.py` builds the expected tree from the source with `xml.etree` (expat), with metadata removed from a namespace list written out in the gate. It compares C14N of the expected tree with C14N of the cleaned output and checks the output is well-formed. `--selftest` is run by `scripts/verify.sh gates`.
- **CSS:** `scripts/gates/css.py` cleans each file and renders the source and the cleaned sheet in Chromium with `scripts/gates/css_render.cjs`, on one fixed page of common elements, network blocked. It compares the screenshots pixel for pixel. A difference counts as DIFFERS only when the report shows a removed external or local reference; otherwise it is FAIL. `--selftest` checks that identical sheets pass and a changed colour fails.
- **xmllint** (run by hand, not in the gate): all 69 cleaned XML outputs are well-formed.

Not run: exiftool and mat2. Both read metadata of images, PDF, ODF and similar files, not generic XML or CSS, so they have nothing to compare here. The SVG gates cover SVG.

## Corpus

Real files come from this machine, read-only, copied to a scratch directory outside the repository.

| Set | Source | Files | Result |
|---|---|---|---|
| XML | shared MIME database, D-Bus, XML catalogue, GLib, GDB and source-highlight data | 60 | 60 pass |
| XML with metadata | Pandoc ODT `meta.xml`, `content.xml`, `styles.xml`, `manifest.rdf`; OOXML `core.xml` (Pandoc, python-docx template) | 7 | 6 pass; `manifest.rdf` refused (root is RDF) |
| XML with metadata, other encodings | LibreOffice configuration and the chardet test set (EUC-JP files declared as EUC-JP) | 10 | 10 refused (non-UTF-8 declared) |
| CSS | Pandoc, node modules, a Go module, the cloud SDK, a Tailwind source sheet, a LaTeX2HTML sheet | 29 | 29 pass, pixels identical in Chromium |

Removals over the XML-with-metadata set (9 cleaned files): 26 metadata elements or attributes (XMP), 28 comments. Removals over the CSS set (29 files): 50 comments (14 files, including licence comments), 105 provenance drops (external or local references, 7 files), 30 unknown blocks (9 files).

Total XML with the 60 + 17 files passing: 69 pass, 8 refused (seven non-UTF-8, one metadata root). Total CSS: 29 pass, 0 refused.

Real refusals are the documented behaviour, not bugs. Generated files were not used: every file here is a real one.

## Mutations (in `scripts/gates/mutate.py`)

All nine caught: XML metadata element kept; XML metadata attribute kept; XML comment written; XML external stylesheet kept; XML entity DTD accepted; XML metadata-only root not refused; CSS external declaration kept; CSS empty output not refused. Each caught by named tests (`TestXML*`, `TestCSS*`, `FuzzXML`, `FuzzCSS`). The external-stylesheet mutation first failed to build (`href` became unused), and was rewritten so that it still uses `href`.

## Fuzzing

- `FuzzXML` (`clean/fuzz_xml_css_test.go`): 60 s, GOMAXPROCS=2, 475,555 executions, no failure.
- `FuzzCSS`: 60 s, no failure after two fixes found by it: a sheet that cleans to nothing was written as an empty file, and a sheet that cleans to a single `@;` lost its rule block, so the output could not be read back. Both are now refused (`TestCSSEmptyResultRefused`).

## Fixes found during the work

- A DTD that declares entities was not refused by its own detection path; it is refused now.
- A non-UTF-8 XML file was refused as "no known signature"; it is recognised as XML and refused with its encoding as the reason.
- An XML document whose root is a metadata element was written as empty output; it is refused.
- CSS: a standalone sheet lost ordinary rules and properties through SVG allow-lists and was not able to keep `@tailwind` or `@layer` directives. The standalone mode keeps them; the Chromium gate found the Tailwind case.
- `TestSVGNotSVGRootIsUnsupported` expected a refusal for a non-SVG XML document. Generic XML is now cleaned, so the test expects XML.

## Known limits

- Unknown vocabularies are kept. Their content is the user's data by design, and the report lists it under Kept.
- A metadata-only XML document is refused, not emptied.
- Text that looks like CSS (braces, no markup) is cleaned as CSS. Its output must still have a rule block, or it is refused.
- A standalone sheet keeps unknown at-rules and their rules as written; the cleaner does not judge their meaning.
- Chromium comparison uses one fixed page. A rule for an element not on the page can change without showing in the screenshot.
- Only the parsers named here are fuzzed; the fixed page does not test every CSS feature.
