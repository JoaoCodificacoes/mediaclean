# Archives: ZIP

The ZIP cleaner reads the archive from its end record and checks every local header against
its central entry. Output is rebuilt: members are stored or deflated, DOS dates are zeroed, extra
fields and comments are dropped, and bytes outside the archive are removed.

Checks, in order of the gate:

- Planted: the generated archive carries a canary in the archive comment, a member comment, an
  extra field and a PNG text chunk. The report must list each as Removed, and the canary must not
  appear in the output bytes.
- Corpus: `zipcheck` on the output (standard library reads it, CRCs pass, no comments or extra
  fields, cleared times, no trailing bytes). `zipsame` compares names, order and unchanged member
  bytes with the source. A cleaned member must equal the same file cleaned on its own.
- Refusals: encrypted, ZIP64, multi-disk, duplicate names, path traversal, absolute names and bad
  member CRCs return typed errors.
- Fuzz: FuzzZIP, 60 s in CI. No panic, typed errors only, cleaning the output again changes nothing.
