# OOXML results

Format group: Office Open XML. Formats: DOCX, DOCM, DOTX (Word), XLSX, XLSM, XLTX
(Excel), PPTX, PPTM, PPSX, POTX (PowerPoint). Macros are kept and listed by
default; hidden content is kept and listed by default, with authors, initials
and dates anonymised. `RemoveHiddenContent` removes hidden slides and sheets,
accepts tracked insertions and moves, drops tracked deletions, and removes
macros.

## Real files

| Set | Source | Licence | Files | Cleaned | Refused | Gate pass | Gate fail |
|---|---|---|---|---|---|---|---|
| govdocs DOCX | govdocs1 research corpus, Word files | public research corpus | 163 | 148 | 15 | 148 | 0 |
| govdocs XLSX | govdocs1 research corpus, Excel files | public research corpus | 37 | 27 | 10 | 27 | 0 |
| python-docx test files | python-docx 1.2.0 sdist (PyPI) | MIT | 45 | 44 | 1 | 44 | 0 |
| python-pptx test files | python-pptx 1.0.2 sdist (PyPI) | MIT | 67 (64 PPTX, 3 PPTM) | 64 | 3 | 64 | 0 |

SHA-256 of the sdist archives: python-docx 1.2.0
`7bc9d7b7d8a69c9c02ca09216118c86552704edc23bac179283f2e38f86220ce`,
python-pptx 1.0.2 `479a8af0eaf0f0d76b6f00b0887732874ad2e3188230315290cd1f9dd9cc7095`.
The govdocs set was not hashed or recorded by URL in this run. Files were
only extracted from the archives and never executed.

Producers: govdocs files come from many Word and Excel versions of the 2000s.
python-docx and python-pptx test files come from Word, PowerPoint and LibreOffice
output, and from the library's own generator. Real PPTX from the govdocs set:
none. XLSX from producers other than govdocs: none obtained.

## Generated files

About 33 OOXML tests in `clean/ooxml_test.go` and 7 in `clean/ooxml_hostile_test.go`
build packages in code with a canary `CANARY7731` in every place listed in the
brief. Each one must be absent from the output. Relationships and
`[Content_Types].xml` are checked for consistency on every output.

## Refusals and reasons

Breakdown of the 15 + 10 + 1 + 3 real refusals:

- DOCX (15): 6 embedded EMF or WMF pictures (no known signature), 6 OLE
  `oleObject` parts, 2 pictures linked to an external file, 1 file with no
  known signature.
- XLSX (10): 6 data connections (`tableSingleCells` with `connectionId`),
  2 legacy OLE compound files, 1 `oleObject` part, 1 `queryTable` part.
- python-docx (1): picture linked to an external local file.
- python-pptx (3): embedded EMF (no known signature), a picture-named EMF
  that holds a PDF, and an unknown package relationship type.

Real files (all sets):

- Embedded EMF image (`no known signature`): EMF and WMF are not parsed.
- Legacy OLE compound file or `oleObject` part: refused. Encrypted OLE files
  return `ErrEncrypted`.
- `queryTable` part and data connections (`connectionId`): refused, because the
  query is external data that cannot be cleaned safely.
- Linked picture (`blip` or `imagedata`) to an external local file: the link is
  removed, so the picture reference cannot be kept. Refused.
- Package relationship of an unknown type (`extendedProperties` variant with
  lower-case duplicate parts): refused as ambiguous.
- A picture-named part (`.emf`, `.png`, ...) whose content is a PDF or ZIP
  container: refused. The PDF trailer rule would drop the picture bytes after
  `%%EOF`. Found on a python-pptx test deck.

Hostile-input contract: every refusal is one of `ErrUnsupported`,
`ErrMalformed`, `ErrEncrypted` or `ErrLimit`. XML DOCTYPE and entities are
refused. XML deeper than 200 levels or over the node limit is refused. Relationships to
missing parts, duplicate names, and path traversal are refused.

## Content gate

`scripts/gates/ooxml.py run CORPUS_DIR CLI_BINARY` checks each file against
its cleaned copy:

- package: zip CRC, content types and relationship targets are consistent;
- tags: `exiftool -j -G1 -a -u` finds no personal field kept;
- text: LibreOffice renders both files to PDF with its own profile and
  timeout; page count, word list and rendered pixels (40 dpi) must match. The
  cleaned copy is rendered under the original file name, because a FILENAME
  field renders the name;
- cells: openpyxl compares every cell value, formula and sheet state.

Exit 2 means not checked and never counts as a pass.

Content gate on the final code of the typed-value round (the same five sets as
before; NOT CHECKED is zero in every set). Each line is PASS / REFUSED / FAIL; NOT CHECKED is zero in every set.

| Set | PASS | REFUSED | FAIL |
| --- | ---: | ---: | ---: |
| govdocs docx | 153 | 10 | 0 |
| govdocs xlsx (openpyxl-unreadable files included) | 33 | 4 | 0 |
| python-docx test files | 44 | 1 | 0 |
| python-pptx test files | 66 | 1 | 0 |
| independent set (28 generated files) | 28 | 0 | 0 |

Refused files and the reason the cleaner gives: oleObject parts (6 docx, 1
xlsx), legacy OLE compound files (2 xlsx), a queryTable (1 xlsx), a linked
DrawingML picture (`a:blip r:link`, 2 docx: shp-inline-shape-access.docx and
313486.docx), a WMF escape record (224041.docx), a content control bound to a
document property (623902.docx), no known signature (641559.docx), an EMF
comment with data (shp-access-ole-object.pptx).

Fixed in this round, each with a test:

- sheet_features_1..4.xlsx: a legacy drawing link whose relationship id was not
  `rIdN` lost its `r:id`, so a hidden comment was drawn as text. Relationship
  references now accept any XML name; the target is still checked.
- shp-shapes.pptx: the SmartArt link from the diagram data to its drawing cache
  was removed, so the diagram was laid out again. The extension is now kept.
  Its table entry is hand-written and not checked against MS-ODRAWXML.
- A picture whose embedded or VML reference points to an external file (017097.docx)
  keeps its placeholder. Linked DrawingML pictures still refuse,
  because the render changes.
- The gate for openpyxl-unreadable workbooks compares XML and CSV per sheet, so
  the six files that were NOT CHECKED are checked.

Gate failures found and fixed on this branch:

- Mac Excel and Mac Office namespaces and `docProps/app.xml` Application and
  AppVersion were removed. LibreOffice then paginated differently and
  recalculated differently. The generator name is kept and listed.
- An empty `r:id` (slide-jump hyperlink) was treated as a dangling reference.
- A DrawingML `lockedCanvas` drawing was dropped as an unknown namespace, so
  one Word page count changed.
- Cached SmartArt shapes (`dsp` namespace) were dropped, so SmartArt text
  disappeared from a deck.
- After merging main (PDF support), an EMF picture that held a PDF trailer
  was cleaned as a PDF and lost the EMF records. Picture-named parts that
  hold a document are now refused.

Elements with no namespace are dropped and listed. The root is kept, because a
VML drawing's root `<xml>` has no namespace.

Namespace drops that remain are extension data only: the chart extension
(`drawing/2007/8/2/chart`), theme extensions and the diagram data extension.
The report names each dropped namespace.

Mutations in `scripts/gates/mutate.py`: eight OOXML mutations, all caught
after the final merge (the ZIP routing mutation was retargeted to the new
detection function).

## Java build

`main` compiles the module to WASM and then to Java bytecode, which caps each
function at 64 KB. The OOXML code first used `regexp`, and `strings.EqualFold`
reached the Unicode case tables, so `unicode.map.init` was too large and
`mvn verify` failed. Those are replaced by hand-written matchers (sheet names
before `!`, generated bookmark names, REF/PAGEREF/NOTEREF fields and external
workbook references). `cd java && mvn -B -q verify` passes on this branch.

## Office review round (on the fix commits after 90e3801)

Survivors fixed: picture and object names (`cNvPr`, `docPr`) replaced, alt
text kept and listed; field instructions with a local or network target
neutralised (FILENAME `\p` removed); content control tags, form field names,
help and status text and macro names removed (content control titles kept
and listed); `paraId`, `textId` and `durableId` removed everywhere; code
names removed except in macro-enabled files; defined name comment,
description, help, status bar and custom menu removed; slide and layout
names removed; hidden defined names listed.

Still open (needs the ECMA-376 schemas, see below): unknown elements and
unknown unqualified attributes in known namespaces (the `madeUp` element and
`foo` attribute, the unknown XLSX attribute on `sheetData` and element in the
worksheet, the unknown element in `p:sld`). These still survive, and the
review's generic plant-every-element test is not written yet.

The content-control title (`w:alias`) is kept and listed, as the review asked.
That keeps a label the author typed in the output.

Blocked: fetching the ECMA-376 transitional XSDs from PyPI was denied by the
auto-mode permission check, so no allow-list tables are generated yet.

## Vocabulary check

The vocabulary now comes from two sources. Neither is a schema, and no schema
was downloaded.

- `clean/ooxml_tokens.txt` (5,373 names) is the token region of LibreOffice's
  OOXML importer, `libooxlo.so` in LibreOffice 24.2.7.2. It was extracted with
  `scripts/gates/ooxml_tokens.py` (NUL-delimited identifiers in one address
  window). It is a superset: it also holds some UNO property names, so it is a
  list of candidates, not a schema. No code from LibreOffice was copied; only
  names are committed.
- `clean/ooxml_observed_elems.txt` (1,163) and `clean/ooxml_observed_attrs.txt`
  (741) are the names the corpus uses, written by
  `scripts/gates/ooxml_observed.py learn`. They recurse into embedded packages.
  The threshold is one real file, so these lists contain every corpus name by
  construction. The corpus therefore cannot test vocabulary coverage; only the
  independent set below can.

Rules at clean time (`clean/ooxml_names.go`, `clean/ooxml_vocab.go`,
`clean/ooxml_values.go`, `clean/ooxml_rules.go`):

- An element in a known OOXML namespace whose local name is in neither list
  refuses the file with ErrUnsupported and names the element.
- An attribute is kept only when its name is listed and its value fits the
  grammar: number, percentage, measure with unit, hex, boolean, GUID,
  relationship id, cell reference or range, language tag, VML coordinate or
  formula, or space-separated tokens that are all listed. Otherwise it is
  dropped and its name is reported.
- Free-text attributes are decided one row each in
  `clean/ooxml_text_review.txt` (kept, neutralised or removed, with a reason).

Element names that the lists do not contain (found by the checks below):
`is` (inline string cell), `sectionLst` (PowerPoint sections, p14),
`TextVAlign` (VML comment box, written by LibreOffice) and `ThreadedComments`
(Excel threaded comments). None of them is in the library or in the corpus.
They are reported, not added by hand. The `extendedProperties` relationship
type is also missing from the lists.

### Results with commit 79dea32

Content gate, `scripts/gates/ooxml.py run`, final binary:

| Set | Files | PASS | REFUSED | NOT CHECKED | FAIL |
|---|---:|---:|---:|---:|---:|
| govdocs-docx | 163 | 151 | 11 | 0 | 1 |
| govdocs-xlsx | 37 | 27 | 4 | 6 | 0 |
| real-pydocx | 45 | 44 | 1 | 0 | 0 |
| real-pyppt | 67 | 65 | 2 | 0 | 0 |
| corpus total | 312 | 287 | 18 | 6 | 1 |
| independent set | 24 | 15 | 9 | 0 | 0 |

Corpus refusals, 18 in all:

- OLE object parts: 7 (six in DOCX, one in XLSX). Legacy OLE compound files: 2.
- Picture whose relationship was removed: 3. These should be external picture
  links; this is not yet verified against the relationship targets.
- EMF comment with data: 2. Step 7 of the plan is not done (see below).
- WMF escape record: 1. All escapes are refused; step 7 is not done.
- Query table part: 1.
- No known signature: 1.
- Relationship type `extendedProperties` not in the lists: 1 (a name gap).

The corpus produced one vocabulary-type refusal (`extendedProperties`), and it
cannot test vocabulary coverage in general (see above). The independent set shows the real rate: 9 of 24 files
are refused, 5 for `is` and 4 for `TextVAlign`. That fails the target of zero
vocabulary refusals. The fix is a name list that contains these names, and that
needs a source the owner approves; it was not done by hand.

Independent set (24 files, kept outside the repository): openpyxl workbooks
(charts, conditional formats, tables, data validation, defined names, comments,
merged cells), python-docx documents (header, footer, table, image, OMML
equation, hyperlink), python-pptx decks (table, chart, notes, an empty
`p:timing` node), flat ODT files converted by LibreOffice (tracked insertion and
deletion, footnote and endnote, comment, list, bookmark, link), and LibreOffice
round trips of the XLSX and PPTX files through ODF. Not covered: SmartArt, real
animations and real pivot tables. All DOCX, PPTX and tracked-change files pass.
The LibreOffice XLSX files with comments fail on `TextVAlign`, and the openpyxl
XLSX files on `is`.

Checks on the final code:

- `go test ./...`: all packages pass, including the free-text tests.
- `cd java && mvn -B -q verify`: exit 0, no ERROR.
- Fuzz, `FuzzOOXML`, with the requested flags (`-test.fuzztime 60s -test.parallel
  1 -test.fuzzcachedir`) and default minimisation: three passes, each stalled at
  4 or 5 executions in the minimisation phase, with no new coverage. These passes
  did not fuzz anything.
- Fuzz with `-test.fuzzminimizetime 0` (the same flags otherwise): three passes
  with 398,225, 370,421 and 421,732 executions, 211 to 242 new coverage inputs
  each, and no failing input.

### Free text review

`clean/ooxml_text_review.txt` has one row for each of the 228 (element,
attribute) pairs whose value fails the grammar on the real files. Counts: 175
kept and listed, 16 neutralised (a later rule rewrites the value), 37 removed.
Each row has a reason. Kept rows include alt text and descriptions, sheet,
table, style, theme, font and defined names, number format codes, list text,
and enumerations that the lists do not contain. Removed rows are identifiers,
credentials (document protection hash and salt), file paths, signer names and
emails, custom XML bindings, and revision text.

`TestOOXMLSurvivingFreeTextIsListed` runs over the real files (through
`OOXML_SURVEY_LIST`). It checks that every surviving free-text pair is listed as
kept or neutralised, and that no removed pair survives. It passes. Equality in
the strict sense is not reached: 8 kept rows never survive the cleaner (the value
was absent, or another rule dropped it), and the 5 neutralised pairs that survive
are placeholders or renamed values, as intended.

The rendering check found one wrong removal: `signatureline@suggestedsigner2`
(a signer's job title) had been removed. It is now kept.

### Open items

- 623902.docx (govdocs-docx) FAIL: the first word renders as "CComputing" in the
  original and "Computing" in the cleaned file. The signer title is not the
  cause (it is now kept). The file has a data-bound content control, a signature
  line and a VML picture; the extra letter is not yet traced. The file is
  reported as FAIL, not fixed.
- Six govdocs-xlsx files (NOT CHECKED): openpyxl cannot read the original
  (`XMLColumnProps.xpath` is None), so the cell comparison cannot run. These
  files were refused by an older rule and are now cleaned; they are not verified.
- The EMF rule is not the one in step 7. EMF+ and GDI group comments
  (BeginGroup, EndGroup) should be kept with their description cleared. Now only
  EMF+ comments and empty comments are kept, and other comments with data are
  refused.
- The WMF escape rule refuses every escape. Step 7 asks to refuse only escapes
  that carry data other than printer or EMF-embedding ones. Not done.

## Fields, identifiers and metafiles

- Field instructions are read across runs in document order (begin, separate,
  end; nesting is a stack). A local or network target is replaced by a space in
  every fragment; the result runs stay. Simple fields (`fldSimple/@instr`) use
  the same decision. Tests: a local path split over runs, a local INCLUDETEXT
  in a simple field, and the page-number regression from 505495.docx.
- `paraId` and `durableId` are renumbered sequentially over all parts in
  sorted part order and document order (`buildIDMaps`), so comment links keep
  working. `textId` is removed.
- Data connection ids (`connectionId`) are removed and cached values are kept.
  Query tables and legacy files stay refused.
- EMF: the header description is cleared; EMF+ comments are kept; an empty
  comment is dropped; any other comment with data refuses the file (a GDIC
  comment in a real deck holds the drawing that shows its text). A bitmap
  record holding a JPEG or PNG stream refuses the file.
- WMF: an escape record refuses the file. Dropping one changed the rendered
  text in the gate.

## Free text

The free-text review is recorded in the table above and in
`clean/ooxml_text_review.txt`. The older sample review of 96 attributes is
superseded by it.

## Typed values and hidden text

Every attribute and text slot that the cleaner keeps has a type, in
`clean/ooxml_types.go`. A value that does not fit its type is replaced by the
schema default, renamed consistently with the references to it, or dropped. A
file is refused only when a required value has no legal replacement
(`fldCharType` on a field character is the case). Text in an element whose
schema has no text is removed.

Types and what the cleaner does with a value outside them:

- identifiers (`id` of bookmarks, drawing objects, notes, comments and so on)
  are renumbered; VML shape ids keep the `_x0000_s` form;
- VML shape types are renamed per part, and the shapes that use them follow;
  a reference to an undefined shape type is dropped;
- relationship ids are renamed `rIdN` in document order, and every reference
  in the part follows; an id that is already `rIdN` keeps its number, so a
  second clean changes nothing;
- style ids are renamed (`StyleN`) through one map for the package; built-in
  style names keep their names; a style reference to an undefined style is
  dropped;
- diagram layout and style label names are renamed through one map for the
  package, so a name used in two diagram parts keeps one output name;
- custom DrawingML guides are renamed per part with their formulas; preset
  adjust names (`adj`) are fixed by the specification and are not renamed;
- enumerations come from a table (placeholder type, arrow and line ends, dash
  styles, field character type, width types, cell types, workbook application,
  border styles); an unlisted value takes the first word of the list, and a
  required one refuses the file;
- theme, colour scheme, font scheme and format scheme names are replaced by
  `Office`;
- formulas in guides are replaced by `val 0`; chart references that name no
  sheet are replaced by `Sheet1!$A$1`;
- languages, colours (hex or a system colour with a tint), URIs (known
  namespaces, kept extensions, graphic data URIs), coordinates, CSS declarations
  (VML `style`), VML path data, GUIDs and decimal tints each have a grammar; a
  value outside it is dropped or replaced as above;
- the generator name and version in the app properties are kept only for known
  generators (Microsoft, LibreOffice, OpenOffice, Google, Apache, WPS) and
  dotted numbers; anything else is removed;
- object names (`cNvPr`, `docPr`) are numbered by position (`Object N`), so
  no input value reaches the output;
- web publishing settings in a workbook are removed.

Free text that stays is shown to the reader or is needed to work, and is listed
in the report as kept:

- visible body text: `w:t`, `w:delText`, `m:t`, `a:t`, shared strings, cell
  values, header and footer text, chart cache values;
- font names: `rFonts`, `font` names and typefaces, `sym` font, `altName`,
  `mathFont`, `rFont`, `name` in the workbook styles;
- style and gallery display names: `w:name`, `aliases`, `docPartGallery`, the
  table style display name in slides, cell style names;
- field instructions and formulas: `instrText`, `fldSimple` instructions, cell
  formulas, shared and data validation formulas, defined names, and the
  `formula1` and `formula2` expressions; formulas must stay to work;
- alt text and titles written by the author: `descr`, `o:title`;
- names that formulas refer to: sheet names, table names and display names,
  column names and unique names, protected range names;
- number formats (`formatCode`, `numFmt`), list level text (`lvlText`), list
  separators, hyperlink tooltips;
- data validation prompt and error messages.

Planted canaries in real files. The canary `CANARY7731` is written into each
distinct (part, element, attribute or text) slot of the real DOCX, XLSX and PPTX
files, the files are cleaned, and each slot where the canary survives is
counted. The budget was 240 s per type; no slot was left unrun.

| Files | Slots | Gone | Refused | Kept | Not run |
| --- | ---: | ---: | ---: | ---: | ---: |
| DOCX (425 files) | 2005 | 1462 | 480 | 63 | 0 |
| PPTX (147 files) | 1250 | 1134 | 75 | 41 | 0 |
| XLSX (106 files) | 860 | 743 | 76 | 41 | 0 |

Before this change, on the earlier binary: DOCX 2005 slots, gone 739, refused
256, kept 118, not run 892 (budget 120 s); PPTX 1250 slots, gone 494, refused
33, kept 57, not run 666 (budget 120 s); XLSX 860 slots, gone 659, refused 76,
kept 125, not run 0 (budget 300 s).

Each kept canary is a free-text slot from the list above:

- DOCX 63: visible text 9; font names 34; style and gallery names 5; field
  instructions 6; alt text and titles 6; list text and tooltips 3.
- PPTX 41: visible text 10; font names 24; alt text 4; number formats 2; table
  style display name 1.
- XLSX 41: visible text 9; font names 10; alt text 1; formulas and validation
  formulas 4; defined names 2; sheet, table and column names 6; validation
  messages 4; number formats 3; cell style name 1; chart cache value 1.

A smaller version of the check is a Go test in `clean/ooxml_typed_test.go`:
`TestOOXMLTypedSlotsHoldNoCanary` (DOCX with canaries in typed slots and a font
table), `TestOOXMLRequiredEnumerationRefuses`, `TestOOXMLTypedValuesReplaced`
(each value type called directly), `TestOOXMLChartReferenceReplaced`,
`TestOOXMLGeneratorNameAndVersionChecked` and
`TestOOXMLVMLTypeReferencesFollowTheRename`.

## Active content

Each kind of active content, and what the cleaner does with it:

- VBA project (`vbaProject`, `vbaProjectSignature`): kept and listed as
  KindScript by default, removed with RemoveHiddenContent. Tested by
  `TestOOXMLMacroEnabledKeptThenRemoved`. The author and module names are not
  inspected.
- ActiveX controls, VBA data, custom UI, Excel 4.0 macro sheets: refused
  (`TestOOXMLActiveContentRefused`). Refusal comes from the unknown relationship
  type, not from a removal rule.
- DDE, DDEAUTO, INCLUDETEXT, INCLUDEPICTURE, LINK, EMBED, IMPORT fields with a
  local, network or web target: the field instruction is removed, its result
  text is kept (`TestOOXMLLoadingFieldsRemoved`). A HYPERLINK field to a web
  address is kept; it loads only when clicked.
- OLE objects embedded as parts: refused.
- Not tested here: web extensions and task panes, external data connections
  refreshed on open, attached templates, and author or module metadata in
  VBA. They are either dropped by the relationship rules or refused by the
  unknown-part rule; no separate test covers each one.

## Planted metadata

`scripts/gates/ooxml_planted.py CLI WORKDIR` generates a docx, an xlsx and a
pptx, each with the canary CANARY7731 in authors, last modified by, titles,
keywords, comments, tracked-change authors, people or authors parts, custom
properties, a hyperlink path, a defined name and an rsid. The canary may
survive only in a part the report lists as kept.

Result: docx PASS (none survives), xlsx PASS (survives only in the defined name,
which the report lists as kept free text), pptx PASS (none survives). The
PowerPoint 2018 authors part needed `authorLst` in the name list before it
could be cleaned.

## Fuzzing

`FuzzOOXML` ran three times for 60 s each on the final code, with
`-test.fuzzminimizetime 0` and a fresh build cache: 827,069, 966,024 and 934,991
executions, no failure.

## Mutations

The 21 OOXML mutations in `scripts/gates/mutate.py` were run on the final code:
all 21 CAUGHT. Twelve are new, one for each typed rule (identifiers, theme
names, style ids, enumerations, guide formulas, diagram names, VML paths, text
outside the schema, chart references, relationship ids, generator names, object
names) and one for the VML shape-type references. The mutation harness did not
copy the review table because it was a `.tsv` file; the table is now
`clean/ooxml_text_review.txt`.

## Java

`mvn -B -q verify` in `java/` passes. The format list gained the ten Office
names (DOCX to POTX), in Go's order.

## Known limits

- Element names outside both lists refuse the file (see "Vocabulary check"). The
  refusal names the element. The independent set (28 files) has none of these
  now; the rate of 9 of 24 was measured before the name list was extended.
- Attributes that the grammar does not match are dropped. Their names are
  reported.
- The name lists are a superset from LibreOffice and a subset from the corpus,
  and they are not a schema.
- Macros are kept and not analysed.
- Fonts are kept and listed. Alt text is kept and listed.
- Bookmarks are renamed by a hash. Field references are rewritten to match.
- Tracked deletions of paragraph marks are approximated.
- Rendering comparison uses LibreOffice, not Word or Excel. Word-only layout
  differences can pass the gate.
- mat2 cannot run here: its Python dependency (PyGObject) cannot be installed.
  exiftool does the tag comparison instead.
- Fuzzing: with default minimisation the engine stalls (see "Results with
  commit 79dea32"). With `-test.fuzzminimizetime 0` it runs normally (see
  "Fuzzing").
- Pivot tables: LibreOffice wrote no pivot part from a data-pilot definition,
  so no pivot table is in the independent set. Not covered.
- SmartArt: covered only by one real deck (shp-shapes.pptx); no generated
  SmartArt.
- Animations and transitions: two generated decks (fade entrance and fade
  transition) and their LibreOffice round trips pass in the independent set.
  Other effect types are not covered.
- Threaded comments, sparklines, x14 conditional formats and validations,
  slicers, chart styles, and Word w14/w15 checkbox names are not in any real
  file here, and their names are not checked against the Microsoft pages.
  Extension names in `clean/ooxml_ext.txt` are hand-written; they are not
  verified against [MS-PPTX], [MS-XLSX], [MS-DOCX] or [MS-ODRAWXML].

## Not done

- Merged `origin/main` (f22a428, PR #16, the v0.4.0 fixes) into this branch in
  564357a. The release branch was merged earlier in 97250e9.
- The name lists are not a schema source. Names not in the lists refuse the
  file; the owner must choose a schema source to widen them.
- Threaded comments: not handled beyond the existing comment rules (see
  "Known limits"). Refuse or drop with a report, never keep silently: not yet
  confirmed for each part in the list above.

## Reproduce

    python3 -I scripts/gates/ooxml.py run CORPUS_DIR CLEAN_BINARY
    GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzOOXML$' -fuzztime=60s ./clean
    python3 -I scripts/gates/ooxml_tokens.py
    python3 -I scripts/gates/ooxml_observed.py learn LIST OUTDIR
