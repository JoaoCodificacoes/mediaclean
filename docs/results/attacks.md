# Attack results

Generated attack files for every format, and what the cleaner does with them. The files are built in
memory by `clean/attack_*_test.go`; none is a real exploit, and active content is the harmless word
`ATKMARK` or an address on 127.0.0.1.

## How it is measured

- `TestAttacks`: 158 large or deep files. Each must end in a safe output or a typed refusal within 10 s
  and 700 MiB of heap. It runs without the race detector, in 37 s.
- `TestActiveContent`: about 485 small files with active content or a second format. The marker must be
  gone, or listed under Kept, and a second clean must give the same bytes. The output is unpacked first.
- `TestFieldSweep`: extreme numbers written over the bytes of a small file of each format.
- `TestCancelStops`: `Clean` returns soon after its context is done.
- `TestZipSlip`: member names and links that leave the target folder.
- Times and memory below: Linux, 4 shared cores, default options, peak resident memory of a process that
  only reads the file and cleans it (an idle process takes 13 MB).

## Bombs and slow files

| Class | Tried | Result | Slowest | Most memory |
|---|---|---|---|---|
| ZIP | nested 42.zip style, members that share data (all sizes and checksums true), one member listed 10000 times, false sizes, ZIP64 sizes of 2^62, 60000 empty members, 60000-byte names, damaged gzip members, 32 levels of archives, 420000 tiny members in archives of archives | cleaned or refused | 7.9 s (3.4 MB, tiny members) | 223 MB |
| gzip | 1000 times expansion, nested, many members, long header fields | cleaned or refused | 0.24 s | 315 MB |
| TAR | sparse file of 60 GB, sparse map, PAX records, links, empty members | cleaned or refused | 0.08 s | 56 MB |
| TIFF, BigTIFF | shared strips and values, overlapping and looping IFDs, thousands of pages, counts near 2^32, JPEG strips | cleaned or refused | 0.26 s | 238 MB |
| PNG | sides of 2^31, overlapping colour profile tags, many profiles, text bombs, many chunks | cleaned or refused | 0.04 s | 50 MB |
| GIF | screen and frame of 65535 x 65535, very many frames | cleaned or refused | 0.02 s | 13 MB |
| JPEG | huge frame, many scans, markers, restarts, fill bytes and profiles, Exif loop | cleaned or refused | 0.04 s | 20 MB |
| WebP, BMP, PNM | many chunks and profiles, false sizes, bad Huffman data | cleaned or refused | 0.03 s | 18 MB |
| JPEG 2000, JPEG XL | huge sides and tiles, many boxes | cleaned or refused | 0.06 s | 31 MB |
| HEIC, AVIF | items that share extents, chains of references | cleaned or refused | 0.23 s | 243 MB |
| PSD, CR2, CR3 | zeros after the image data, deep descriptors, shared entries, many records | cleaned or refused | 0.04 s | 43 MB |
| SVG, SVGZ, XML, XMP | billion laughs, quadratic expansion, external entities, deep nesting, 100000 attributes, thousands of prefixes, UTF-16, pictures in pictures | cleaned; entities refused | 1.3 s (127 KB) | 165 MB |
| CSS | open blocks, strings and comments, many rules, imports, variables that name each other | cleaned or refused | 1.4 s (767 KB) | 24 MB |
| Word, Excel | many paragraphs, attributes, fields, relations and formulas; a 60 MB string table in 70 KB; every cell declared | cleaned or refused | 1.3 s (70 KB) | 379 MB |
| OpenDocument, EPUB | repeated cells, many parts, prefixes, references and identifiers | cleaned or refused | 1.2 s (116 KB) | 39 MB |
| PDF | Flate, LZW, ASCII85 and run-length bombs, chained filters, shared and looping objects, page tree cycle, huge Size, open strings, many forms, values and profiles | cleaned or refused | 0.39 s | 239 MB |
| MP4, MOV | tables for 2^32 samples, overlapping chunks and runs, offsets near 2^63, many boxes | cleaned or refused | 0.06 s | 142 MB |
| Matroska, AVI, WAV, AIFF, ASF | many and deep elements, lacing, false sizes and packet counts | cleaned or refused | 0.12 s | 32 MB |
| Ogg, FLAC, MP3 | long packets, many streams, blocks, tags and frames, false tag sizes | cleaned or refused | 0.16 s | 78 MB |

The field sweep wrote about 1.4 million changed files, from generated files and from 151 real samples.
There was no panic, and none took longer than 6 ms.

Time grows in proportion to the file, or the file reaches a limit. `Clean` returns within 100 ms of its
deadline for most files. One long text in a style sheet, or a tag with thousands of prefixes, can take
300 ms.

## Files under 1 MB that cost the most

| File | Time | Memory | Bound |
|---|---|---|---|
| Word, 945 KB with 4.5 million empty paragraphs | 6.2 s | 1.6 GB | 5 million elements in one part (`MaxEntries` x 50) |
| Word, 68 KB with 50 MB of text and 1.2 million paragraphs | 2.7 s | 690 MB | the same, and `MaxDecompressedBytes` |
| Excel, 70 KB with 60 MB of shared strings | 1.3 s | 380 MB | `MaxDecompressedBytes` |
| SVGZ, 61 KB with 60 MB of spaces | 1.5 s | 310 MB | `MaxDecompressedBytes` |

These stay inside the default limits on purpose. A real workbook of 5 MB (100000 rows, 8 columns) takes
7 s and 1.1 GB, so a lower default would refuse normal files. A program that takes uploads from
strangers should set lower values of `MaxDecompressedBytes` and `MaxEntries`, and a deadline.

## Limits that depend on the file

These hold beside the limits in `Options`. "Closest real file" is the highest use among 12652 real files.

| Limit | Value | Closest real file |
|---|---|---|
| Bytes read again through tables of the file | `MaxDecompressedBytes` + 8 x (file + decompressed bytes) | 10% (EPUB) of the files that are cleaned |
| XML nodes and CSS rules in all passes | 1048576 + 8 for each byte of the file | 35% (EPUB full of formulas); next 8% |
| PDF values | 1048576 + 1 for each 2 bytes of the file | 5% |
| Attributes of one XML tag | 100000 | 0.06% |
| Pixels of one GIF frame | `MaxPixels` | 2% |
| Colour profile tags, all together | twice the profile | 50%; a profile without overlaps cannot pass 50% |
| Scans of a JPEG in the upload processor | 500 | 9 scans |

Large normal files, made for this test: workbooks with 1 million cells, a Word file with 30000 paragraphs,
PDF files with 10000 pages and with 1.8 million lines, and an MP4 of one hour. All are cleaned, and none
comes above 40% of a limit in this table.

`MaxEntries` (100000 by default) refuses an SVG with more than about 100000 elements, such as a detailed map, and a
fragmented MP4 with thousands of fragments (one hour with a fragment for each second). `MaxDecompressedBytes`
(64 MiB by default) refuses Office files with more content than that, such as an ODS sheet of 100000 rows and 8 columns.
Raise them for such files.

## Active content

| Class | Tried | Result |
|---|---|---|
| Word | DDE, INCLUDE, LINK, IMPORT, EMBED, DATABASE and RD fields, also split, nested and with switches first; remote templates, frames, pictures and OLE; script links; ActiveX; alternative chunks | removed or refused; macros are kept and listed |
| Excel | DDE formulas | refused |
| Excel, ODS | WEBSERVICE, IMAGE, DDE, RTD, CALL and similar functions | kept and listed as script |
| OpenDocument | DDE declarations and sources, scripts, remote pictures and frames | removed; scripts are kept and listed |
| EPUB | script links, remote sources, `srcset`, `srcdoc`, `formaction`, `ping`, `background`, `manifest`, meta refresh; local paths in `cite`, `longdesc`, `profile` and `itemid` | removed; script elements are kept and listed |
| PDF | JavaScript, Launch, OpenAction, AA, embedded files, names written as `/J#61vaScript`, content replaced by an update | removed or refused |
| SVG | scripts, event attributes, foreignObject, `javascript:` and `data:` with spaces and entities, remote `href` | removed or refused |
| XML | scripts, XInclude, XSLT | kept and listed: the vocabulary is not known |
| CSS | `expression()`, `behavior`, `-moz-binding`, escapes, `@import` | removed; `http` addresses are kept and listed |
| Media | MP4 `dref` addresses, QuickTime reference movies, Matroska attachments, ASF script commands, ID3 addresses and objects, compressed and unsynchronised ID3 frames | removed or refused |
| Two formats in one file | ZIP, PDF, HTML, PHP and an executable before, after and inside each format | removed, refused or listed |
| Look-alikes of known attacks | ImageMagick MVG, MSL and SVG delegates, EPS, DjVu note for ExifTool, PDF with JBIG2 data and PDF named as GIF, WebP Huffman data | removed or refused; JBIG2 and WebP picture data is copied, not decoded |
| Paths | `../`, absolute, drive, UNC and NUL names, links out of the folder | removed or refused |

The cleaned files open in a second program: Python `zipfile`, `tarfile` and `xml`, `qpdf --check` and
`ffprobe`, except generated media with frame data that no player can decode.

A file that harms only the program that draws it is not refused: nested `use` elements in SVG, or a TIFF,
WebP, PSD or JPEG 2000 file with a huge picture. `MaxPixels` is not applied to those formats.

## HTTP service

| Attack | Result |
|---|---|
| Slow body, false `Content-Length` (also 2^40) | 400 after 20 s; no slot is held, other uploads are not delayed |
| Client that does not read its answer | no slot is held; the connection closes after 2 minutes |
| Endless chunked body | cut at `-max-bytes`, 600 MB peak |
| Two or negative lengths, bad chunk sizes | 400 |
| Slow headers, 2 MB of headers, 100000 headers | closed after 10 s, 431, 431 |
| Limits raised by query | not possible |
| Multipart body | 415: the body is the file itself |

A body is held in memory in full. The bodies and answers of all requests together stay below
`-max-concurrent` x `-max-bytes`, by default the number of cores x 256 MiB; a body that would pass that gets
503. The process needs about three times that sum. Measured with 4 slots and JPEG files of 100 MB: 1 upload 660 MB,
4 at once 1.6 GB, 12 at once 3.3 GB with 5 of them answered 503. The container image uses 2 x 64 MiB.
A client that fills the sum with slow bodies can still make others get 503 until its time is up, so
limit the connections for each client in the proxy.

## Java

The fifteen most expensive files, one after the other in one instance with the default 256 MiB cap and 30 s limit.
WebAssembly in the JVM is about 20 to 45 times slower than the Go program.

| File | Result |
|---|---|
| Word part chain (2.9 MB), EPUB identifiers (120 KB), PDF with chained filters (900 bytes) | cleaned in 24 s, 21 s and 3.6 s |
| ZIP with damaged gzip members, OpenDocument with many parts, PDF values, shared TIFF strips, ZIP with long names | `LimitExceededException` after 1.4 to 13 s |
| CSS variables, Word nodes (50 KB) and 50 MB of text (58 KB), Excel formulas and shared strings, SVGZ (51 KB), deep ZIP archives (3.0 MB) | `CleaningTimeoutException` after 30 s |

The JVM used at most 472 MB of heap. After every file, a normal file was cleaned in 23 to 156 ms. A limit of 1 s stops the
work after 1.0 s. A 50 KB file can thus keep one instance busy for the whole time limit: set a shorter one
for uploads from strangers.

## Not covered

- An exact quine ZIP or gzip file. Archives nested deeper than the limit are covered.
- JPEG 2000 and JPEG XL files that are valid up to a deep point and then attack. Their bombs are refused early,
  so only the first checks are reached; the field sweep reaches further.
- Bombs made for DNG and ARW, and tiled TIFF, apart from the field sweep.
- Very deep MP4 boxes inside a valid track.
- HLS playlists: the format is not supported and is refused.
- `web/`, the upload preparation in the browser. The command line program was not attacked on its own: it calls the
  same code.
- Opening the outputs in Microsoft Office, in image editors or in browsers.
- Bytes hidden inside compressed JPEG, PNG and WebP picture data (a known limit, see the README).
