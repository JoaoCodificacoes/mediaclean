# ZIP64 (read and write)

## Behaviour

- **Read.** An archive with a ZIP64 end locator is read through the ZIP64 end record, which must
  sit directly after the central directory and directly before the locator. The end record's 16 and
  32-bit fields may hold the sentinel values (0xFFFF, 0xFFFFFFFF) or must agree with the ZIP64 record.
  A member whose size or offset is the sentinel takes it from the ZIP64 extra field (id 0x0001), in
  the order uncompressed, compressed, offset (central) or uncompressed, compressed (local). A
  local header whose size disagrees with its central entry is refused as malformed, even when the
  central entry matches the data.
- **Write.** The output has ZIP64 records if and only if the input had them. The record and locator
  are written directly after the central directory, the end record carries sentinels, and the
  member count can exceed 65,535. Local headers and central entries carry no extra field (the input's
  ZIP64 extra field is removed and reported).
- **Refused (typed error):** multi-disk archives (ErrUnsupported); a ZIP64 record with extensible
  data (ErrUnsupported); a ZIP64 record that is not directly after the central directory, so a gap
  is never read as data (ErrUnsupported); a member larger than 4 GiB (ErrLimit); a bad record
  signature, counts that disagree, or a directory that runs past its record (ErrMalformed).

## Bugs found on the way

- Finding merges were a linear search, so an archive with many unknown members was quadratic: 48 s
  for 65,541 empty members. Merges now use an index (`mergeFinding`); the same test takes 1.5 s.
- The work budget counted ticks, about three per member, so a 65,541-member archive hit the
  100,000-entry limit. The budget is now 8 ticks per entry (`tickBudgetPerEntry`), which still bounds
  total work.
- A ZIP64 directory with a gap before its record was reported as malformed; a gap is unsupported.

## Gate and corpus

`scripts/gates/zip.py` reads source and output with Python's `zipfile` (CRC check included), runs
`unzip -tq` on the output, and checks names, order, contents (unless a removal is inside a member,
which that member's own gate covers) and the ZIP64 records.

| Source | Files | Result |
|---|---|---|
| Go standard library `archive/zip` testdata (`zip64.zip`, `zip64-2.zip`) | 2 | 2 pass |
| Go module cache archives (gonum, Go OpenTelemetry, golang.org/x/net, Go SQLite and others) | 6 | 4 pass; 2 refused: decompressed data exceeds 64 MiB |
| Generated in tests (`archive/zip` with 65,541 members, hand-built ZIP64 extra fields) | 3 | pass through `Clean`, read back by `archive/zip` |

The two refusals are the decompressed-data limit, not a fault: those archives hold more than 64 MiB
of content, which this version does not inflate.

## Tests and fuzzing

- `clean/zip64_test.go`: sentinels and extra fields read; 65,541 members written with ZIP64 records and
  read back; bad record signature refused; gap refused; local size disagreement refused (both the ZIP64
  and the plain header cases).
- `FuzzZIP` (existing target): 60 s, GOMAXPROCS=2, 826,311 executions, no failure.

## Mutations (ZIP64 entries in `scripts/gates/mutate.py`)

Six, all caught: record signature not checked; gap accepted; sizes not read from the extra field;
local sizes not compared (first survived: its test was refused by the inflate check instead, so
`TestZIPLocalSizeDisagreesWithDirectoryRefused` was added); output without the locator.

## Known limits

- Archives with extensible ZIP64 records, multiple disks, members above 4 GiB, or a non-standard layout
  are refused.
- Real ZIP64 files come from the Go source tree and the module cache. No ZIP64 archive from a second
  writer (for example a Java or Office file) was available, so the writer side is checked only by
  zipfile and unzip, not by a second producer's files.
- The fuzz target has no ZIP64 seeds yet (the seed builder needs a testing.T).
