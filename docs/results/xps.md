# XPS and OXPS (refused)

XPS and OXPS are OPC packages: ZIP archives with a fixed-document sequence and fixed pages. This
version does not clean them and never treats them as a plain ZIP.

## Behaviour

- A ZIP package with any member named `*.fdseq`, `*.fdoc` or `*.fpage` (case-insensitive) is
  refused with ErrUnsupported: "XPS or OXPS document (a ZIP package this version cannot clean)".
  The check runs over all members before the generic OPC check, because an XPS package usually
  also contains `[Content_Types].xml`, which would otherwise read as Office Open XML.
- No output is produced for a refused XPS (`Result.Data` is nil).
- Detection by content: the ZIP signature, then the part names above.

## Tests

- `TestXPSRefused` (`clean/xps_test.go`): three synthesized packages with XPS part names, including
  one without `[Content_Types].xml` (before the fix this was cleaned as a plain ZIP), and an OXPS
  with lower-case names. Each must be refused with a typed error that names XPS and produces no output.
- `TestZIPDocumentPackagesAreRefused` (existing) covers the generic OPC refusal.

## Corpus

No real XPS or OXPS file exists on the build machine, and LibreOffice cannot export XPS here, so
no real file was tested. The packages in the tests are built with the part names XPS writers use,
which is a weaker proof than a real file. Real XPS files from public sources should be added to
the corpus before a release.

## Mutations

Two, both caught by `TestXPSRefused` or the existing ZIP document test: the XPS part-name check removed; the
generic OPC content-types refusal removed. The family is a refusal only, so there is no content
gate or fuzz target for it; the ZIP fuzz target covers the parser.

## Shared OPC code (for after the merge)

The Office agent's OPC code (in its own clone, not copied here) has the package reader this refusal is a
stand-in for: content-type and relationship parsing. After merging, its relationship and
content-type reader should be shared, so that a clean XPS cleaner can reuse it. This branch did not
copy or read that code.

## Known limits

- XPS and OXPS are refused, not cleaned. A future cleaner must remove document properties,
  thumbnails and XPS-specific metadata and keep the fixed pages' content.
