# OpenDocument and EPUB results

Formats: OpenDocument (ODT, ODS, ODP, ODG and the templates OTT, OTS, OTP, OTG) and EPUB 2 and 3.
Other OpenDocument types (chart, formula, database, image, master document, web page) are refused
as unsupported. OOXML and iWork packages are not covered here.

## Status

Done: both cleaners, their tests, the content gates, the sweep tests, the mutation list and the
fuzz targets. Open items are listed under "Known limits and what is not done". The mutation and
fuzz runs are listed under "Run results" and were rerun on the committed state.

## Per-format table

Real: files from public sources (see "Corpus and licences"). No generated ODF files are used. The
45 EPUB 3 sample trees were packed into `.epub` containers here (stored `mimetype` first), so their
content is real and the container is generated.

| Format | Inputs | Cleaned | Refused | Content gate |
|---|---|---|---|---|
| ODF (ODT, ODS, ODP, ODG, OTT, OTS, OTP, OTG) | 35 | 33 | 2 | 33 PASS, 0 FAIL, 0 NOT CHECKED |
| EPUB 2 and 3 | 49 | 42 | 7 | 42 PASS, 0 FAIL, 0 NOT CHECKED (content gate); 42 PASS (link gate, listed documents); script gate: 42 rc 0, 7 refused by rule |

The 35 ODF inputs come from three test-data packages (odfpy 1.4.1, ezodf 0.3.2, pyexcel-ods3 0.6.1).
In the current run all 35 were run: 33 were cleaned and gated, and 2 were refused by rule (below).
An earlier pass counted 36 files and ran 35; that count was not repeated in this pass.

## Refusals and why

| File | Reason |
|---|---|
| ODF `emb_spreadsheet.odp` | An object picture in `ObjectReplacements/` is a format this package does not clean. A picture that cannot be cleaned refuses the document. |
| ODF `nasty.odt` | Its DOCTYPE declares an entity that the content uses. Entities are never expanded, so the reference is malformed. |
| EPUB `idpf-WCAG.epub` | Two package documents. This cleaner handles one. |
| EPUB `idpf-accessible_epub_3.epub`, `idpf-georgia-cfi.epub`, `idpf-georgia-pls-ssml.epub` | A pronunciation lexicon (`EPUB/lexicon/en.pls`, W3C PLS namespace). This cleaner does not review that namespace. Its root would be removed and the file written as an empty XML document, so the book is refused. |
| EPUB `idpf-cc-shared-culture.epub` | Caption file (`EPUB/captions/cc-en.xml`, TTML namespace). Not reviewed; refused for the same reason. |
| EPUB `idpf-indexing-for-eds-and-auths-3f.epub`, `idpf-indexing-for-eds-and-auths-3md.epub` | An Adobe page template (`EPUB/css/page-template.xpgt`, ADE namespace). Not reviewed; refused for the same reason. |

`idpf-cc-shared-culture.epub` was refused before the merge with main, because it holds a WebM video
and the EPUB cleaner had no video cleaner for it. After the merge the Matroska and WebM cleaner from
main cleans the video. It is refused again since the namespace review below: its TTML caption file is
in a namespace the cleaner does not review.

ODF document-property fields (`text:modification-date` and similar) are no longer a reason to refuse.
The field is kept with `text:fixed="true"`, so it shows the text it holds, and its stored date value is
removed. `api-for-odfpy.odt` is cleaned on this basis and its rendering is identical (96 pages).

Refused by rule, not by file: hidden sheets, rows, slides or text under RemoveHiddenContent (the
corpus has none; speaker notes are kept and listed, as before), encrypted packages, DRM
(`rights.xml`), a DOCTYPE that declares entities, and a non-UTF-8 declared encoding.

## What the cleaners remove, keep and refuse

### Shared XML rules (`clean/xml_policy.go`, `clean/odf_xml.go`)

- Namespace allow-list. Elements and attributes in a namespace outside the reviewed set are removed
  and reported. The reviewed set is the OpenDocument 1.2 and 1.3 namespaces, the LibreOffice
  namespaces `loext` and `calcext` (calc extension), the OpenOffice `office` namespaces of 2004 and
  2009, the Chemical Markup Language namespace (`chem` elements hold text in real books), and the
  EPUB, XHTML, SVG, SMIL, MathML, OPF, NCX and OCF namespaces. The `xml` namespace is kept. A
  namespace declaration is kept while its prefix is used in a value or text: an OpenDocument formula
  (`of:=...`) needs it.
- ODF schema check. In the OpenDocument namespaces, an element or attribute the ODF schema does not
  define is removed and reported. The table is generated from the OASIS ODF 1.2 RELAX NG schema by
  `scripts/gates/gen_odf_names.py` (`clean/odf_schema_names.go`). Two standard names the 1.2 table
  omits are kept by an explicit extras list: `text:page-count` (a page-number field) and
  `style:contextual-spacing`. The ODF 1.3 schema was not retrievable from the sources available, so
  names added in 1.3 are removed and reported, never silently kept.
- `data-*` attributes are removed (application data).
- Link policy. `href`, `src`, `data`, `poster` and `xlink:href` keep only `http`, `https`, `mailto`,
  fragments inside the document, and paths to a member of the package that stays inside it. Local
  files (`file:`), UNC and absolute paths, drive letters, data URIs and paths that leave the package
  are not kept. An anchor (`a`, `text:a`) keeps its element and text and loses only the target. Any
  other element with a disallowed target is removed with its content. Reports name the element,
  never the target.
- CSS policy (`cssSheetFiltered`, the filter standalone CSS uses; `epubStyleAttr` for style
  attributes). Standalone CSS keeps http and https addresses and lists them, as main does. In an EPUB
  package they are removed with their rule or declaration and listed, in `url()`, `@import`,
  `@font-face` `src`, `image()`, `image-set()`, `src()` and `@namespace`. Any other URL scheme
  (`file:`), `//host`, home paths and remote `@namespace` strings are removed in both. An escaped
  `url(` (`u\72l(`) gets the same result as the plain form. An escaped `data:` is removed, while a plain
  `data:` picture is cleaned; the two differ there, on purpose. A reference to a member of the package
  stays. Comments are removed from CSS files, `style` elements and `style` attributes. A sheet or
  attribute that does not parse is emptied and listed.
- XML comments, processing instructions (except the XML declaration) and DOCTYPE declarations are
  removed. Nesting is limited to 256 and a part may hold 100,000 nodes.

### ODF (`clean/odf.go`)

- Removed: thumbnails, `manifest.rdf` and other RDF, `VersionList.xml`, `layout-cache`, UI
  configuration (`Configurations2`), signatures (`META-INF/documentsignatures.xml`), unlisted
  members, zip times, extra fields, comments, the bytes after the end record and the archive comment.
  Metadata: author, dates, editing history, generator, keywords, subject, description, user-defined
  fields. Settings: printer name and setup, the saved view, any setting holding a file path.
  Revision identifiers (`rsid`). Unreferenced pictures: a picture that no XML part refers to is
  removed and reported. DDE links to other applications are removed.
- Anonymised, kept: annotation and tracked-change authors and dates (`Anonymous`,
  `2000-01-01T00:00:00`). Annotation creator initials are removed with the author.
- Shape names (`draw:name` on shapes) are replaced with generated names in document order, unless
  another attribute refers to the name, in which case it is kept and listed. Resource names
  (gradients, markers, layers) are never renamed.
- Kept and listed: `dc:title` and `dc:language`; macros in `Basic/` and `Scripts/` (removed with
  RemoveHiddenContent); speaker notes, office scripts and event bindings (removed with
  RemoveHiddenContent); user-field declarations and their values; style display names.
- Hidden content (`table:display="false"`, `table:visibility` collapse or filter,
  `presentation:visibility="hidden"`, `text:display="none"`): with RemoveHiddenContent the file is
  refused, because removal is not implemented; without it the content is kept and listed.
- Refused: encrypted manifest entries, a `mimetype` that is not first and stored, an OpenDocument
  type outside the eight supported, a picture that cannot be cleaned (when referenced), a field that
  shows a removed metadata property, and hidden content under RemoveHiddenContent.

### EPUB (`clean/epub.go`)

- The package document keeps the identifier (replaced), `dc:title`, `dc:language`, the modified date
  (fixed to `2000-01-01T00:00:00Z`), the manifest, the spine, the guide and the cover reference.
  Everything else in the metadata is removed and listed, including creators, contributors, dates,
  subjects, descriptions, publishers, rights, Calibre and Sigil tags, other identifiers and links.
  `collection` elements are removed.
- The identifier is `urn:mediaclean:` followed by 32 hex digits, a hash of the cleaned book. The
  book is cleaned once with a placeholder, the hash is taken over that output, and the book is
  cleaned again with the hash as its identifier. Two books with different content therefore get
  different identifiers; the same book gets the same identifier on every run. The identifier is
  written to the OPF, the NCX `dtb:uid` and the font key.
- Manifest items get generated identifiers (`item1`, `item2`, ...) in document order, and the spine
  (`idref`), `fallback`, `media-overlay` and `refines` references are updated to match. The
  identifiers do not carry text.
- Obfuscated fonts (IDPF scheme) are re-keyed with the hash-derived identifier. The old key is found
  by checking that each font de-obfuscates to a known font signature; the book is refused when no
  candidate works.
- NCX: `docAuthor`, `navInfo` and `dtb:generator` removed, `dtb:uid` replaced, other `dtb:*` kept.
- XHTML, SVG and SMIL: comments, processing instructions and DOCTYPE removed; a DOCTYPE is replaced
  with `<!DOCTYPE html>`. Head `meta` naming an author, generator or date is removed. The namespace
  and link policies apply.
- CSS members and the CSS of content documents: comments and disallowed references removed.
- Images, audio and video: cleaned as files of their own; a failure refuses the book.
- Scripts (`text/javascript`, `application/javascript`, `application/ecmascript`) and the script
  elements of XHTML content documents: comments are removed by a small lexer (`clean/epub_jscomment.go`)
  that keeps string, template and regular expression literals and tells a division from a regular
  expression by the previous token. The cleaned scripts are checked with `node --check` (see the
  script gate). WebVTT captions are kept byte for byte and listed as kept.
- The OPF guide takes the link policy: a local target is removed and the element kept. The NCX
  `pageMap` is not an EPUB 3 element; the vocabulary check (below) removes it as an unknown NCX element.
- OPF metadata links (`<metadata><link>`, for example to a sidecar metadata file) and the links of an
  OPF `<collection>` are removed on purpose, because they point at files that can hold the original
  metadata or an index the publisher did not ask to keep. The package link gate counts them and does
  not require them to survive.
- Fonts: kept byte for byte (re-keyed when obfuscated) and listed; their name tables are not cleaned.
- Refused: `rights.xml`, any encryption other than the IDPF font scheme, two or more package
  documents, a manifest item missing from the archive, a media type this cleaner does not handle, an
  obfuscated font whose key cannot be found.

## Active content

Rule: an element that loads a remote resource or runs a script when the document opens is removed
and listed, or neutralised and listed. A hyperlink keeps its remote target, because the reader
follows it. Scripts and macros are kept and listed by default; they are removed
under RemoveHiddenContent. Every item is listed in the report as Removed or Kept.

| Item | Default | With RemoveHiddenContent | Test |
|---|---|---|---|
| ODF Basic and script libraries (`Basic/`, `Scripts/`) | Kept, listed as KindScript ("macro kept") | Removed | `TestODFMacrosKeptAndListedByDefault` |
| ODF `office:scripts` and `script:event-listener` pointing to a package macro | Kept, listed as KindScript | Removed | `TestODFMacrosKeptAndListedByDefault` |
| ODF event listener pointing outside the package (for example `dom:load` to a missing macro) | Removed, listed (provenance) | Removed | `TestODFActiveContentRemoved` |
| ODF DDE links and `office:dde-source` | Removed, listed | Removed | `TestODFActiveContentRemoved` |
| ODF linked sections (`text:section-source`) and linked sheets (`table:table-source`) to a remote target | Removed, listed | Removed | `TestODFActiveContentRemoved` |
| ODF OLE objects (`draw:object-ole`) and plugins (`draw:plugin`) to a remote target | Removed, listed | Removed | `TestODFActiveContentRemoved` |
| ODF remote pictures (`draw:image` to http or https) | Removed, listed; the frame stays | Removed | `TestODFActiveContentRemoved` |
| ODF form controls with a remote submit target (`form:form`, `form:button`) | Control kept, submit target removed, listed | Same | `TestODFActiveContentRemoved` |
| ODF hyperlinks (`text:a`) to a remote target | Kept (followed on a click) | Kept | `TestODFActiveContentRemoved` |
| EPUB inline event handlers (`onclick`, `onload`, ...) | Removed by the vocabulary check, listed | Removed | `TestEPUBActiveContentRemoved` |
| EPUB remote images, video posters, stylesheets, scripts (`src`, `href`, `poster`) | Removed, listed | Removed | `TestEPUBActiveContentRemoved` |
| EPUB CSS: remote `url()`, `@import`, `@font-face` `src`, `image()`, `image-set()`, `src()`, `@namespace`, escaped forms | Declaration or rule removed, listed | Same | `TestCSSRemoteReferencesRemoved`, `TestCSSRemoteAttributeRemoved` |
| EPUB iframes, objects, base elements | Removed (not in the vocabulary, or a remote target) | Removed | `TestEPUBActiveContentRemoved` |
| EPUB forms (`action` to a remote target) | Submit target removed, control kept, listed | Same | `TestEPUBActiveContentRemoved` |
| EPUB `meta http-equiv="refresh"` | Removed, listed (loads another page on open) | Removed | `TestEPUBActiveContentRemoved` |
| EPUB inline `<script>` elements | Kept, listed as KindScript ("runs when the page opens") | Removed, listed | `TestEPUBActiveContentRemoved`, `TestEPUBInlineScriptRemovedWithRemoveHiddenContent` |
| EPUB JavaScript members | Kept, listed as KindScript | Refused (removing a member would need every reference rewritten) | `TestEPUBActiveContentRemoved` (listing) |
| SVG event attributes, `script`, `handler`, `iframe`, `embed`, `object` | Removed by the SVG cleaner, listed (SVG rules of this package) | Same | existing SVG tests |

Not done, and stated plainly: macros and inline scripts that are kept are not analysed. Code in them
may still contact a server or run when the book or document opens. They are listed as kept so the
reader sees them. The cleaner does not run or read them beyond the XML and comment rules.

Gate: `scripts/gates/active_content.py ORIGINAL CLEANED` scans the cleaned output for every item
above that must go (remote targets on non-anchors, form submit targets, meta refresh, inline `on...`
attributes, DDE elements, listeners to non-package targets). It reports how many the original held.
Result on this commit: the original EPUB books held remote targets in 26 of 48 books (for example
16 in one book); the cleaned EPUB books hold none. The ODF corpus holds no such targets.

## Content gates

ODF: `scripts/gates/odf_content.py ORIGINAL CLEANED`. LibreOffice converts each file with its own
profile and a timeout. Compared: page count, extracted text (whitespace normalised) and a SHA-256 of
each page rendered at 60 dpi. Exit 0 PASS, 1 FAIL, 3 NOT CHECKED.

EPUB: `scripts/gates/epub_content.py ORIGINAL CLEANED`. The spine is read in reading order with
`xml.etree` (no DTD fetch, no entity expansion). For each spine document, compared:

- visible text, with whitespace normalised. Not visible, so not compared: SVG `title`, `desc` and
  `style`, and XHTML `style` and `script`. The count of excluded characters is printed.
- links: the original's links (`a`, `link`, `img`, `image`, `source`, `use`) that the link policy
  keeps must match the cleaned file's links exactly. The gate uses a port of the same rule
  (`link_allowed`); the links the rule removes are counted and printed, not required to match.
- spine images by decoded pixels.
- epubcheck 4.2.6 (`--mode exp`): errors and fatal errors must not rise.

EPUB script gate: `scripts/gates/epub_scripts.py ORIGINAL CLEANED`. Each JavaScript member and
each script element of an XHTML or SVG content document is checked with `node --check`. A script
that parsed before and fails after is a FAIL. Exit 0 PASS, 1 FAIL, 3 NOT CHECKED (no node).

EPUB package link gate: `scripts/gates/package_links.py ORIGINAL CLEANED`, for EPUB and ODF. It checks every
document the package lists (EPUB manifest items and the OPF; the members in `META-INF/manifest.xml` for
ODF). A reference (`href`, `src`, `data`, `poster`, `xlink:href`, NCX and guide `src`, CSS `url()` and
`@import`) that resolves to a listed member must still be present, unchanged, in the cleaned document,
and its target must still exist. The fragment and query are ignored when resolving. Documents the
package does not list are removed on purpose and are counted, not checked. Exit 0 PASS, 1 FAIL.

Vocabulary: XHTML, OPF and NCX elements and unqualified attributes are checked against allow-lists
(`clean/epub_vocab.go`: HTML and ARIA names, the SVG names inside XHTML, OPF 3 and NCX from their
specifications). An unknown unqualified attribute is removed and listed. An unknown XHTML or SVG element
is unwrapped, so its text and children stay. An unknown OPF or NCX element is removed. Free-text
attributes that stay (`title`, `alt`, `aria-label`, `placeholder`) are listed as kept. Namespaced
attributes are not checked by this list; they are handled by the namespace policy.

Known gate exclusion: SVG `title` and `desc` are removed and SVG `style` is minified by the existing
SVG cleaner. The gate leaves those out of the text comparison, so SVG text is not fully checked.

## Review of 29e89a3

- Links: a reference was cut at a colon after a fragment or query (`p01.xhtml#xywh=percent:0,0,100,43`).
  A scheme is now a letter-first run of letters, digits, `+ - .` before the first colon and before any
  `/ ? #`. The same rule is used for ODF, page map, SMIL, NCX and OPF links (`urlScheme`). Before the
  fix, `idpf-haruko-ahl.epub` lost 148 links and `idpf-horizontally-scrollable-emakimono.epub` lost 32.
  Both now pass the package link gate. The old EPUB gate had the same bug in its port, which is why it
  reported the 32 removals as expected; it is fixed too.
- Link gate: `scripts/gates/package_links.py` (EPUB and ODF; see "Content gates"). Result on the
  cleaned outputs: all 48 EPUB books PASS and all 33 cleaned ODF files PASS (including the
  four template formats), each with a true exit code of 0.
  SVG pictures inside an EPUB were cut out of the SVG pages (three books failed); the SVG cleaner now
  keeps a reference to a picture the package holds.
- Unknown attributes and elements: the vocabulary check (`clean/epub_vocab.go`) replaces the earlier
  behaviour, which kept unknown unqualified attributes on every element. In the planted deep.epub test
  file the survivors went from 571 to 0.
- Sweep: the sweep test injects its markup into every element at every depth (ODF and EPUB), not only
  the first elements.
- ODF document-property fields: kept with `text:fixed="true"` instead of refusing the file. A field
  that lacks the attribute gets it added (an earlier version wrote only to existing attributes and
  rendered the date empty; the render gate caught it).
- ODF schema table: the generator missed element names given through a choice, so 35 text-namespace
  names were removed as undefined, including `text:bookmark-ref`. The generator reads them now.
- Merge with main: zip64 argument and format list.

## Review of dce4652

Generator and checker: a planted-markup generator and a checker kept outside the repository. Every planted string contains
`CANARY7731`. Status of each finding:

| Finding | Status |
|---|---|
| Unknown-namespace attributes and elements in content.xml | Removed and reported |
| `meta:creator-initials` on an annotation | Removed with the author |
| `text:a` to `file:///` | Link text kept, target removed |
| `draw:image` to `../../x` | Element removed; reported |
| Linked sections, OLE links, database ranges, DDE sources, linked templates | Any `xlink:href` on another file is removed; DDE elements removed |
| `draw:name` | Replaced with generated names, unless referred to (then kept and listed) |
| `style:display-name` | Kept and listed under Kept, as the review asked |
| `office:scripts` | Kept and listed; removed under RemoveHiddenContent |
| Unreferenced `Pictures/unused.jpg` | Removed and reported |
| Hidden sheets, slides and text under RemoveHiddenContent | Refused with ErrUnsupported; never reported as cleaned |
| EPUB `data-*`, unknown-namespace attributes | Removed |
| EPUB `link rel` to `file:///` | Removed |
| EPUB CSS comments inside `style` elements and attributes | Removed |
| EPUB `@import` and `url()` with local paths | Removed or replaced |
| EPUB NCX `dtb:generator`, OPF `collection` | Removed |
| EPUB manifest identifiers holding text | Generated and consistently referenced |
| EPUB shared placeholder identifier | Replaced by a hash of the cleaned book; fonts re-keyed with it |
| EPUB OPF guide and NCX page map with `file:///` targets | Link policy applied; a local target is removed, the element kept (test `TestEPUBGuideAndPageMapLinksCleaned`) |
| EPUB JavaScript and inline script comments | Removed by the lexer; cleaned scripts checked with `node --check` (script gate) |
| EPUB CSS comments in style attributes | Removed (found by the policy test; was a leak before the review) |
| EPUB conditional comments (`<!--[if ...]>`) | Removed with the other XML comments |

Remaining in the adversarial samples, all kept and listed: the style display name, a user-field
value, the document title, and a macro under `Basic/`. The EPUB sample has no remaining markers.
In the EPUB OPF, `dcterms:modified` keeps a `scheme` attribute that names the date format
(`dcterms:W3CDTF`); it describes the fixed modified date, not a person.

Not done from the list: scripts and captions in EPUB are kept without cleaning, by design, and their
comments stay.

## Merge with main and the Java build

This work was merged with main (45ed840 at the time), which adds PDF, Matroska, Ogg, TIFF, PSD,
HEIF and the in-process Java library. Conflicts were in `clean/clean.go`, `clean/format.go`,
`clean/detect.go` and `scripts/gates/mutate.py`; both sides were kept. The detection fix for ZIP packages (`detectZIPPackage`) is kept in `clean/detect.go`.

The Java build compiles the Go module to WebAssembly and then to JVM bytecode, one method per WASM
function, with a size limit. The first build failed on `unicode.map.init.2`, which the `regexp`
package pulls in. The CSS link policy used two regular expressions; they were replaced by a byte
scanner (`cssLinkPolicy` in `clean/xml_policy.go`) with the same rules. `cd java && mvn -B verify`
passes on the final code: BUILD SUCCESS, 36 tests.

## Tests, canaries and fuzzing

- Canary `CANARY7731` is planted in ODF metadata, content, settings, styles, thumbnails, macros,
  configuration, version list, RDF, signatures, unlisted members, pictures, the archive comment and
  the bytes after the end record; and in EPUB metadata, NCX, XHTML head, comments, processing
  instructions, DOCTYPE, CSS, package files, unlisted members, pictures and the archive comment.
  Checked raw and inside every member.
- Sweep (`clean/sweep_test.go`): every XML part of an ODF and an EPUB package gets an unknown
  namespace declaration, an unknown attribute, a `data-*` attribute, an unknown element with text, a
  comment and a processing instruction, at the root and the first three element starts. This covers
  the root and the first levels of the tree, not every depth; deeper elements are covered only by the
  policy tests. None may survive
  in the output.
- Policy tests (`clean/policy_test.go`): the link rule table, the CSS rule, hidden content refused
  or kept, EPUB links, styles, identifiers and manifest ids, unreferenced pictures and kept display
  names.
- Hostile: packages cut at every 97th byte, and 400 bit flips per package (half in the first 128
  bytes). An inflate bomb refuses with a limit error. The hostile run found a panic in package
  detection, fixed in `clean/detect.go`.
- Identifier tests: two books with different content get different identifiers; the same book gets
  the same identifier on every run; the NCX mirrors the OPF identifier; the font key follows it.
- Idempotence: `Clean(Clean(x)) == Clean(x)`, and the second report removes nothing, for ODF and EPUB.

## Exiftool comparison

Sensitive-looking tags read by exiftool (filesystem times excluded):

| Set | Files | Before | After | What remains |
|---|---|---|---|---|
| ODF | 32 | 145 | 5 | `dc:title` and `dc:language`, kept by design |
| EPUB | 48 | 455 | 237 | placeholder-form identifier, `dc:title`, `dc:language`, guide reference titles, language variants of titles, the `scheme` of `dcterms:modified` |

mat2 was not run: its pycairo dependency fails to import on the build machine
(`cairo._cairo` missing), so mat2 gives no result. exiftool was used instead.

## Corpus and licences

Hashes are of the files as downloaded. The licence column is what the source package or file states.

| Source | SHA-256 | Size (bytes) | Licence as stated |
|---|---|---|---|
| Project Gutenberg, ebook 11 (`.epub.noimages`) | 625ab7b2388bfdc2252f4154a03469258788c77caa62aeb9727e08d4c55800fa | 136759 | Public domain in the United States (notice in the book) |
| Project Gutenberg, ebook 1342 | cb0d439ee71c4a14f18249759ad5bf1f753b201a298ccb0b10b53536bf5818b6 | 609131 | Public domain in the United States |
| Project Gutenberg, ebook 2701 | 7d985ed9126b58766bbf1f43816a4ef79e65f80b815384020e153f1995d47074 | 722877 | Public domain in the United States |
| Project Gutenberg, ebook 84 | 4af39abf2fce568360b493c01d3d1a1be8cdf01ab2d819cac58c32b9320af4d6 | 294205 | Public domain in the United States |
| IDPF epub3-samples, repository archive at the default ref | f67b0fcde2797edeba9dc217d74eb6bbcba15a5572de2eb1f2ab245d10510a80 | 200597812 | CC-BY-SA 3.0 unless a sample says otherwise (repository README); per-sample exceptions were not checked |
| PyPI sdist ezodf 0.3.2 | 000da534f689c6d55297a08f9e2ed7eada9810d194d31d164388162fb391122d | not recorded | MIT |
| PyPI sdist odfpy 1.4.1 | db766a6e59c5103212f3cc92ec8dd50a0f3a02790233ed0b52148b70d3c438ec | not recorded | Apache-2.0 or GPL-2.0 (both licence texts in the sdist; package classifiers list both) |
| PyPI sdist pyexcel-ods3 0.6.1 | 53740fc9bc6e91e43cdc0ee4f557bb3b252d8493d34f2c11d26a93c53cfebc2e | not recorded | New BSD (LICENSE in the sdist) |
| OASIS ODF 1.2 RELAX NG schema (`v1.2/os`) | not recorded | 450728 | OASIS copyright notice in the file; used only to generate the name table |

## Run results (commit 84da8e8)

- Content gates: ODF 33 PASS, 0 FAIL (2 refused by rule). EPUB 48 PASS, 0 FAIL (1 refused:
  `idpf-WCAG.epub`, two package documents).
- Render gate (`odf_content.py`): 33 of 33 cleaned ODF files render identically in text and pixels.
- Package link gate (`package_links.py`): 33 of 33 ODF files and 48 of 48 EPUB books PASS, each with
  exit code 0.
- Active-content gate (`active_content.py`): 33 ODF and 48 EPUB outputs with exit code 0. The original
  EPUB books held remote targets in 26 books; the cleaned books hold none.
- Script gate (`epub_scripts.py`): all 48 books pass, each with exit code 0.
- Mutations (`scripts/gates/mutate.py`, own files, `MUTATE_PATHS=clean/odf,clean/epub,clean/xml_policy.go,clean/svg.go,clean/job.go`):
  52 selected. 50 CAUGHT (10 of them rerun alone after the batch run showed build failures that did
  not reproduce on an idle machine). 2 SURVIVED: the OPF and the NCX element vocabulary checks. On every
  input tried, the earlier cleaning stages already remove the same elements and attributes, so the
  mutation changes nothing observable; the vocabulary check is kept as a second layer. Not checked: the
  rest of the mutation list (other families) was not run in this pass.
- Java build: `cd java && mvn -B -q verify` exits 0 on 84da8e8. The Java format list was regenerated from
  the Go constant order (ODF and EPUB added), because the format test compares them.
- Go tests: `go test ./...` passes; no `regexp` or `unicode` import in non-test code of `clean/`.
- Fuzz, final build (`go test -c` binary, `-test.fuzzminimizetime=0x -test.parallel=1`, a fresh cache
  for each run, three 60-second runs per target):
  - FuzzODF: 123,938, 102,182 and 89,131 executions; no failing input.
  - FuzzEPUB: 95,575, 119,507 and 110,844 executions; no failing input.
  - FuzzODFXML: 2,555,952, 2,758,574 and 2,519,635 executions; no failing input.
- Mutations (`python3 -I scripts/gates/mutate.py` with `MUTATE_PATHS`). Paths `clean/odf`, `clean/epub`,
  `clean/xml_policy`, `clean/svg_css` and `clean/css`: 63 selected, 60 CAUGHT, 3 SURVIVED. Paths `clean/css`,
  `clean/epub`, `clean/svg_css` after the standalone http rule was restored: 36 selected, 35 CAUGHT, 1 SURVIVED.
  The survivors do not change the output. The manifest is rebuilt, so its media types are never read; a
  second namespace policy call does the same work; `http-equiv` already removes `refresh`, and with it the
  reload; in a package sheet a quoted `@namespace` string is refused by the package rule anyway.
- Earlier stall (FuzzODF and FuzzEPUB executed 2 to 7 inputs in 60 seconds, exit 0): the fuzzer spends up to
  60 seconds minimizing each new input by default. The same behaviour showed in FuzzPDF, a different format,
  so the stall is not in the cleaners. With minimization off, as above, the runs execute normally.

## Value loss, namespaces and second clean

Gate: `scripts/gates/oxloss_gate.py ORIGINAL CLEANED` (ODF and EPUB). For each XML part present in
both files it counts element text, the text after an element's end tag, attribute values and empty
elements. A rename keeps its count, so a generated name is not a loss. Any loss, or any element left
empty by cleaning, that has no line in `scripts/gates/oxloss_allow.txt` fails. Each line has a
reason. `--list` prints every loss with an example. Members removed from the package are counted by
folder and extension.

Result on the final build: 75 of 75 pairs pass. The package link gate now compares a fragment by the
element it reaches, because identifiers are renamed. Links keep their meaning and the gate says so.

### What is lost, and why

Removed by design (documented above): document metadata (creator, contributor, dates, rights, subject,
description, publisher, source, format, generator, identifier scheme, user-defined fields, statistics,
editing history, rsid), thumbnails, RDF and XMP metadata, UI configuration, the layout cache, and
package members the manifest does not list. Metadata links (licence links and their refines) are
removed with the metadata; the stylesheet links are kept, and the link gate checks them.

Removed as active content: XML Events triggers (`ev:` namespace, an action run on an event), and
figure-gallery bindings, which name a handler that runs code for a media type. An empty bindings
element is removed with them, because the schema needs at least one entry.

Removed for the reader's privacy or as session state (judgement, see the open items):
- The saved view (`ooo:view-settings`: window position, cursor, zoom, sheet selection) and the
  printer settings. They do not change the content, but they change how the file opens.
- A remote `<base href>`. Relative links resolve against it, so it sends the reader to a website. The
  relative links that depended on it lose their target and are removed with it.

### Fixed in this pass

These losses changed how a file looked or worked, and are now kept:
- EPUB: an `epub:type` on an anchor was judged as the HTML `type` attribute and removed. The vocabulary
  rules now match unqualified attributes only.
- EPUB: NCX `version="2005-1"`; `meta http-equiv` with `Content-Style-Type`, `Content-Script-Type`,
  `Content-Language` and `default-style`, each with the content its kind needs; `collection` roles
  `index` and `preview`; the `data-nav` item property; `baseProfile` was checked (see the open items).
- EPUB: SVG inside XHTML lost its `id`, `class` and `style`. Clip paths (`clip-path="url(#clip1)"`) and
  the fill of each path were removed. They are kept now.
- EPUB: the SSML namespace (`ssml:ph`, `ssml:alphabet`) is kept and listed as needed by a reading
  system to pronounce the word.
- ODF: `fo:fit-to-size="shrink-to-fit"`, `style:cell-protect="protected"`, `style:protect="size"`, and
  a clip rectangle written with spaces (`rect(0cm 0cm 0cm 0cm)`) were removed. They are kept now.

Emptied elements are removed, not left empty: a config value that does not fit its type, a DC language
that does not fit, and bindings. Containers that the schema allows empty (`office:meta`,
`style:text-properties` after the rsid is removed) are on the allowlist with that reason.

### Bugs found by the second-clean check and the canary

- A second clean changed the bytes of some files. Three causes, each fixed: a namespace declaration
  whose only use was a value removed later (the namespace check now runs again after the typed
  policies); an empty text node written as `<style></style>` on one clean and `<style/>` on the next
  (the writer treats an empty text node as no content); and a placeholder identifier that followed the
  first output's bytes.
- EPUB documents whose root element is in a namespace the cleaner does not review (a PLS lexicon, a
  TTML caption file, an Adobe page template) had the root removed, and were written as empty XML. They
  are refused now (see the refusal table).
- An unused namespace declaration survived when its prefix appeared inside text, because the check was
  a substring match (`Q:` matched `q`). The check matches a whole name, so `xmlns:q="http://x/CANARY7731"`
  is removed. Eleven planted outputs are free of the canary.
- The identifier collector read each EPUB member and charged it to the same decompression limit as the
  cleaning pass, so a 11 MB package was refused at 64 MiB. The collector now has its own count.

### Second clean (`scripts/gates/second_clean.py`)

Each file is cleaned, then the output is cleaned again. Result on the final build: 71 files stable, 9
refused by the first clean (7 EPUB, 2 ODF), 0 changed on the second clean, no crash.

### Slot attack (`plant2.py`, final build)

42 files under the tool's 400 KB limit that have at least one slot result: 31 ODF (18 ODT, 8 ODS,
4 ODP, 1 ODG) and 11 EPUB. 5620 slots: 4344 gone, 377 refused by the cleaner, 899 kept, 0 not run. The kept
slots are:
- visible text: 340 (`#text`); `title` and `alt` text on EPUB images and links: 55;
- listed as kept: EPUB `class`, `style`, `epub:type` and `summary` (204), ODF display names, sheet names,
  bullet and number suffixes, and formulas and conditions (needed to calculate or to show);
- needed to render or to work, listed: font names and font families, settings keys (`config:name`),
  shape geometry, and the SSML pronunciation.

Earlier single-format runs for comparison: ODF 5029 slots, 4097 kept before the typing work and 402 kept
after the last measured fix; EPUB 1146 slots, 847 kept before the identifier and typing work and 487
kept after. The final run is the only one that covers both formats on the same build.

### Open decisions

These need a decision by the person reviewing the work. The cleaner's current behaviour is in brackets.

1. SVG `title` and `desc` (removed). They are the accessible name of a picture, read by assistive
   technology. They are also free text that may hold names or notes, and the SVG test suite asserts the
   removal (`TestSVGRemovesTitleAndDescription`). Keeping them needs that test changed.
2. The saved view and printer settings (removed). Zoom and window position do not change the content.
3. `collection` elements (removed as series metadata). An index or preview collection declares a
   document that stays in the package, so its declaration is lost too.
4. The PLS, TTML and Adobe page-template namespaces (refused). Keeping them needs a reviewed vocabulary
   for each, and the captions and lexicon are visible or read-aloud content.
5. The remote `base` (removed), and the relative links that resolved against it.

### Not done in this pass

- The mutation list (`scripts/gates/mutate.py`) and the fuzz targets were not rerun on this build.
  The fuzz targets were last run before the typed EPUB policy and the identifier map.
- The slot run used the build before the identifier-collector fix. The 11 MB EPUB that the fix
  restored was refused in that run.
- The SVG `baseProfile` on a standalone SVG is still removed; it is an advisory profile and the
  drawing does not depend on it.

## Known limits and what is not done

- ODF 1.3: the schema table is from ODF 1.2. Names added in 1.3 are removed and reported. Retrieving
  the 1.3 schema failed from the sources available.
- ODF hidden content: hidden sheets, rows, slides and text are refused under RemoveHiddenContent,
  not removed. Without it they are kept and listed.
- ODF user-field values and style display names are kept and listed.
- ODF embedded objects are cleaned one level deep (`Object N/`); nested objects are not inspected
  beyond that.
- ODF `draw:name` values referred to by other attributes are kept; only unreferenced shape names are
  replaced.
- EPUB scripts: the lexer is not a JavaScript parser. A template literal's `${...}` containing a
  backtick is not handled. The script gate runs `node --check` on each script before and after; a
  script that stops parsing is a FAIL, and a script that did not parse before is not counted.
- EPUB captions (WebVTT) are kept without cleaning.
- SVG content in these packages is cleaned by the SVG rules in `clean/svg.go`.
- EPUB fonts keep their name tables, which can hold copyright and designer strings.
- EPUB: one package document per book.
- EPUB links: a root-relative link such as `/wiki/...` is removed, because the cleaner cannot tell a
  website path from a local one. The gate counts these removals.
- The SVG gate exclusion described above.
- Vocabulary limits: SVG uses one union attribute list, not a list per element, so an SVG attribute is
  kept if any SVG element may carry it. SMIL media overlays are not covered by the vocabulary check;
  only the namespace and link policies apply to them. Unknown XHTML elements are unwrapped rather than
  refused, so a non-standard wrapper is dropped but its text is kept.
- ODF schema table: it is generated from the ODF 1.2 RELAX NG schema. Element names given through a
  choice of names were missing before the review (`text:bookmark-ref` and 34 other text names); the
  generator now reads them, and the table gained them and lost none.
- XML: a DTD-based entity beyond the predefined ones refuses the part; a non-UTF-8 declared encoding is
  refused (reported as malformed).
- Not obtained: LibreOffice core test documents, ODF Toolkit test documents, and Standard Ebooks.
- mat2 was not run (see above).
- The CSS rules are those of `clean/css.go`: one filter for standalone CSS and for the CSS of EPUB
  packages.

## Reproduce

```sh
go test -count=1 ./clean
GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzODFXML$' -fuzztime=60s ./clean
GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzODF$' -fuzztime=60s ./clean
GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzEPUB$' -fuzztime=60s ./clean
go build -o mediaclean ./cmd/mediaclean && ./mediaclean FILE.odt FILE.epub
python3 -I scripts/gates/odf_content.py ORIGINAL.odt CLEANED.odt
python3 -I scripts/gates/epub_content.py ORIGINAL.epub CLEANED.epub
python3 -I scripts/gates/oxloss_gate.py --list ORIGINAL CLEANED
BIN=./mediaclean python3 -I scripts/gates/second_clean.py FILE...
python3 -I scripts/gates/gen_odf_names.py SCHEMA.rng > clean/odf_schema_names.go && gofmt -w clean/odf_schema_names.go
python3 -I scripts/gates/mutate.py
scripts/verify.sh quick
```
