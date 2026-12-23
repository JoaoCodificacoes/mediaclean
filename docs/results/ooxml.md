# OOXML results

Family: Office Open XML. Formats: DOCX, DOCM, DOTX (Word), XLSX, XLSM, XLTX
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

Final content gate, all sets, on the final HEAD (before the last
documentation commit): every cleaned file that was not refused passes
package, tags, text (LibreOffice text and pixels) and cells.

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

## Known limits

- Known-namespace elements and unqualified attributes are kept without a
  per-item finding. The reason is that the spreadsheet schema uses unqualified
  attributes everywhere, and the cleaner does not model every element of the
  known schemas. Unknown namespaces and namespace-less elements are dropped
  and listed; unknown namespaced attributes are dropped and listed.
- Macros are kept and not analysed.
- Fonts are kept and listed. Alt text is kept and listed.
- Bookmarks are renamed by a hash. Field references are rewritten to match.
- The check for references to removed sheet names is textual and conservative.
- Tracked deletions of paragraph marks are approximated.
- Rendering comparison uses LibreOffice, not Word or Excel. Word-only layout
  differences can pass the gate.
- mat2 cannot run here: its Python dependency (PyGObject) cannot be installed.
  exiftool does the tag comparison instead.
- Fuzzing: `FuzzOOXML` ran for 60 seconds with default minimisation and found
  no failure, but the engine stalled on minimisation after about 7 executions.
  A 40-second run with `-fuzzminimizetime=0` made about 157,000 executions at
  about 3,350 per second, with no failure. The `FuzzZIP` target stalled in the
  same way on this machine.

## Not done

- LibreOffice core test files and XLSX from producers other than govdocs.
- mat2 comparison.
- Real PPTX from the govdocs set.

## Reproduce

    python3 -I scripts/gates/ooxml.py run CORPUS_DIR CLEAN_BINARY
    GOMAXPROCS=2 go test -run='^$' -fuzz='^FuzzOOXML$' -fuzztime=60s ./clean
    python3 -I scripts/gates/mutate.py
