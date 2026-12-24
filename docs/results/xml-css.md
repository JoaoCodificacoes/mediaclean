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
| DOCTYPE with a public or system identifier and no internal subset (an identifier may contain the word ENTITY) | removed | KindStructure |
| UTF-8 byte order mark | dropped (it is not part of the document) | not reported |
| UTF-16 text with a byte order mark (either byte order) | converted to UTF-8, the declaration names UTF-8 | Kept, one line |
| element, attribute or text of an unknown vocabulary (including no namespace) | kept as the user's data | Kept, one line per vocabulary with the count |

Refused (typed error):
- DOCTYPE with an internal subset (the part in square brackets, which can declare entities and attribute defaults) (ErrUnsupported). The SVG cleaner refuses it too;
- declared encoding other than UTF-8, US-ASCII or UTF-16 with a byte order mark (ErrUnsupported);
- a root element that is a metadata element: removing it would leave no XML (ErrUnsupported);
- a name with a namespace prefix that no element declares (ErrMalformed; XML and SVG). Fuzzing found that such a name was written without its prefix, which made invalid output;
- not well-formed, a second root element, text after the root, nesting past MaxDepth (ErrMalformed, ErrLimit).

### CSS (`clean/css.go`, standalone mode of the SVG rules in `clean/svg_css*.go`)
Standalone mode keeps ordinary rules, properties, selectors and at-rules. It removes:
- every comment, with a licence comment (`/*! */`) reported as a comment too;
- a sourceMappingURL, because it sits in a comment;
- an `@import` that is not a relative path, http or https URL (KindProvenance);
- a url(), image(), image-set() or src() string, and the declaration or rule holding it, when the target leaves the sheet's place (KindProvenance): `file:`, another URL scheme, a Windows drive path, a UNC path, a protocol-relative URL (`//host`), `~`, or an absolute path into `/home/`, `/Users/` or `/root/`. A declaration with one removed reference is removed whole.

It keeps, and lists under Kept:
- relative paths (the picture or font beside the sheet), fragments (`url(#id)`) and root-relative paths (`/img/x.png`);
- http and https URLs (one line per report, not fetched by the cleaner);
- a `data:` URI of a picture type is cleaned by the cleaner for that type within the job's limits and written back as base64; a `data:` URI of a type with no cleaner (a font) is kept as written and listed; one that cannot be decoded is removed with its declaration.

Refused (typed error): a sheet with no rule block left (ErrUnsupported), so that the output still reads back as CSS; invalid UTF-8 (ErrUnsupported); a sheet the parser rejects (ErrMalformed).

Detection: XML by a strict parse of the whole document (a non-UTF-8 declaration is XML too, so it is refused with a reason). CSS only after every other format is ruled out, and only when the first token is not `<`, the text is UTF-8 and the parser accepts it.

## Gates

- **XML:** `scripts/gates/xml.py` builds the expected tree from the source with `xml.etree` (expat), with metadata removed from a namespace list written out in the gate. It compares C14N of the expected tree with C14N of the cleaned output and checks the output is well-formed. `--selftest` is run by `scripts/verify.sh gates`.
- **CSS:** `scripts/gates/css.py` cleans each file, writes the source and the cleaned sheet beside a stand-in picture at every relative path they name, and renders a fixed page with each in Chromium (`scripts/gates/css_render.cjs`). The page links its sheet as a file, so relative paths resolve; every http or https request is answered with the stand-in picture, and other network requests are aborted. The screenshots are compared pixel for pixel. A difference counts as DIFFERS only when the source names a reference that leaves the sheet's place and the report removed one. Otherwise, including a removed relative or http(s) reference, it is FAIL. `--selftest` checks that identical sheets pass, a changed colour fails, and a dropped relative `url()` fails. A mutation that drops relative `url()` is caught by the unit tests (`TestCSSRelativeURLsKept`, `TestCSSImageSetReferences`).
- **XML:** `scripts/gates/xml.py` also runs on UTF-16 copies of the real files (both byte orders, declaration rewritten to UTF-16), made in a scratch directory.
- **xmllint** (run by hand, not in the gate): the cleaned XML outputs are well-formed.

Not run: exiftool and mat2. Both read metadata of images, PDF, ODF and similar files, not generic XML or CSS, so they have nothing to compare here. The SVG gates cover SVG.

## Corpus

Real files come from this machine, read-only, copied to a scratch directory outside the repository.

| Set | Source | Files | Result |
|---|---|---|---|
| XML | shared MIME database, D-Bus, XML catalogue, GLib, GDB and source-highlight data | 60 | 60 pass |
| XML with metadata | Pandoc ODT `meta.xml`, `content.xml`, `styles.xml`, `manifest.rdf`; OOXML `core.xml` (Pandoc, python-docx template); LibreOffice configuration files | 10 | 9 pass; `manifest.rdf` refused (root is RDF) |
| XML, other encodings | chardet test set (EUC-JP files declared as EUC-JP) | 7 | 7 refused (EUC-JP, not UTF-8 or UTF-16) |
| XML as UTF-16 | the real XML files above (UTF-8 files re-encoded, both byte orders) | 140 | 138 pass; 2 refused (RDF metadata root, as above) |
| CSS | Pandoc, node modules, a Go module, the cloud SDK, a Tailwind source sheet, a LaTeX2HTML sheet | 29 | 29 pass, pixels identical in Chromium |
| Adversarial | the hand-written `a.css` (external, local and data URIs) and `bom.xml` | 2 | `a.css` pass (the removed `file:` target is not drawn, so pixels are the same); `bom.xml` pass |

Removals over the XML-with-metadata set (9 cleaned files): 26 metadata elements or attributes (XMP), 28 comments. Removals over the CSS set (29 files): 50 comments (14 files, including licence comments), 105 provenance drops (external or local references, 7 files), 30 unknown blocks (9 files).

Total XML over the 77 real files: 69 pass, 8 refused (seven EUC-JP, one metadata root). Adding the adversarial `bom.xml` (pass) and `xxe.xml` (refused): 70 pass, 9 refused, 0 fail. Total CSS: 29 pass, 0 refused, 0 fail; with `a.css`, 30 pass.

Real refusals are the documented behaviour, not bugs. Generated files were not used: every file here is a real one.

## Mutations (in `scripts/gates/mutate.py`)

All nine caught: XML metadata element kept; XML metadata attribute kept; XML comment written; XML external stylesheet kept; XML entity DTD accepted; XML metadata-only root not refused; CSS external declaration kept; CSS empty output not refused. Each caught by named tests (`TestXML*`, `TestCSS*`, `FuzzXML`, `FuzzCSS`). The external-stylesheet mutation first failed to build (`href` became unused), and was rewritten so that it still uses `href`.

## Fuzzing

- `FuzzXML` (`clean/fuzz_xml_css_test.go`): 60 s, GOMAXPROCS=2, 475,555 executions, no failure.
- `FuzzCSS`: 60 s, no failure after two fixes found by it: a sheet that cleans to nothing was written as an empty file, and a sheet that cleans to a single `@;` lost its rule block, so the output could not be read back. Both are now refused (`TestCSSEmptyResultRefused`).

## Fixes found during the work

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
- A document that uses named entities from an external DTD (for example `&nbsp;` in XHTML) is refused as not well-formed, because the DTD is not loaded.
- Legacy encodings other than UTF-8 and UTF-16 (EUC-JP and similar) are refused. Converting them needs a transcoding table outside the Go standard library.
- UTF-16 without a byte order mark is not converted and is refused.
- Stand-in pictures in the CSS gate are one colour; a picture-dependent difference is checked only for presence, not content.
