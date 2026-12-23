# Progress

Owner-facing status for the clean package work (v0.2.0 to v0.6.0). Updated after each step.

## Now

- v0.2.0: release-ready commit `28cbd57` (replaces `dd76fb8`). CI run 51337610986: go and web green.
  Part A fixes: FLAC frame walk (bytes after the last frame were kept), SVG CSS custom properties and
  selectors, planted appended-data cases. Results: docs/results/v0.2.0.md.
- Part B (v0.3.0) in progress. ZIP: done (code, tests, FuzzZIP, planted, corpus 27/6/0, 6 mutations).
  Results: docs/results/v0.3.0.md. OOXML, ODF, EPUB, TAR, XML/CSS, torrent: not started. Results in docs/results/v0.2.0.md; CI run 51331865918 green. Part B (v0.3.0) not started; the v0.7 plan is in docs/PLAN.md.

- v0.2.0 is verified: 127 pass, 20 refused, 4 not checked, 0 fail across 151 corpus files;
  16 of 16 mutations caught. Measured numbers and limits: `docs/results/v0.2.0.md`.
- Tags cannot be pushed from this session (HTTP 403). The release-ready commit is recorded below;
  the owner tags it.
- v0.3.0 (ZIP family, Office, ODF, EPUB, torrent, XML) not started.

## Done

- docs/PLAN.md committed (copy of the plan, including the Proof standard).
- clean package: JPEG (incl. MPO), PNG, GIF, WebP, BMP, PNM, SVG/SVGZ, ISO base media, WAV, AIFF/AIFC,
  FLAC, MP3. Raw ADTS refused (see results, Dropped).
- cmd/mediaclean CLI with -inspect, -hidden, -json, -include-values, -drop-color-profile.
- Gates: scripts/gates (same, recover, decodes, tags, canary), corpus runner, gate self-test,
  mutation runner. Entry point: scripts/verify.sh (quick, gates, corpus).
- Tests: clean (40), cmd/mediaclean (6), bounded exhaustive planPayload check, FuzzClean.
- Proof skill: .claude/skills/verify-mediaclean (SKILL.md and features/).
- Decision log: docs/decisions.tsv (append-only).

## Failing

- nothing known in v0.2.0 gates. Known limits are listed in docs/results/v0.2.0.md.

## Next

- No corpus hash manifest yet, and no scheduled corpus workflow (plan item).
- v0.3.0 needs: ZIP-family and OOXML/ODF/EPUB structure rules, a torrent and XML cleaner, and the
  same gates (same, recover, decodes, tags, canary) with real files per family.

## Release-ready commit

- v0.2.0: `5a498d122770792a8db3cdbf7dfc22e2398c063f`. CI run 51224372676: go and web jobs succeeded.
