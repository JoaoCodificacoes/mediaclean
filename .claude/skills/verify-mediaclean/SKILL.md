---
name: verify-mediaclean
description: Prove that the mediaclean clean package removes metadata and keeps media intact. Use when changing a cleaner, adding a format, preparing a release, or checking a bug report about a file that was cleaned wrongly.
---

# Verify mediaclean

The clean package (`clean/`, CLI `cmd/mediaclean`) must do two things: remove every
personal or identifying field, and keep every picture and sound byte. This skill is
how to check both, from a clean clone, with the same commands CI and the release use.

## Launch

From the repository root, with Go 1.26 or later and Python 3 with Pillow:

    scripts/verify.sh quick

This runs gofmt, go vet, the race-enabled tests and the gate self-test. It needs no
network and no corpus.

## Doctor

Before trusting a result, confirm the tools the gates use are present:

    which ffmpeg ffprobe exiftool flac
    python3 -c "import PIL; print(PIL.__version__)"

A missing tool makes a gate report NOT CHECKED. That is never a pass. Install the
tool, or say in the release notes that the check did not run.

## Drive

Real files are not committed. Put them in a local directory (for example a
subdirectory per format family) and point `MEDIACLEAN_CORPUS` at it:

    MEDIACLEAN_CORPUS=/path/to/corpus scripts/verify.sh corpus
    MEDIACLEAN_CORPUS=/path/to/corpus scripts/verify.sh corpus v02/f00

The second form filters by a substring of the path. The runner
(`scripts/gates/corpus.py`) cleans each file in a copy and gives each one exactly
one verdict:

- PASS: cleaned and every applicable gate passed.
- REFUSED: the cleaner refused with a typed reason. Refusals are listed, not hidden.
- NOT CHECKED: a gate could not run, because the tool is missing or the independent
  decoder already rejects the source. The output is not judged by that gate.
- FAIL: a gate failed, or the cleaner crashed. A FAIL blocks a release.

## Evidence

Each gate is a separate tool, so a bug in the cleaner cannot pass its own check:

- `same` (images): Pillow decodes the source and the output; every frame's RGBA
  pixels must match. For an MPO source only the first picture is compared, because
  the second picture is dropped by policy and reported as a removed item.
- `same` (media): ffprobe lists the audio and video streams; ffmpeg's framemd5 of
  each stream's packets must match, in order. Metadata streams are not compared.
- `recover`: the file must end where its structure ends (JPEG EOI, PNG IEND, GIF
  trailer, RIFF/FORM sizes, ISO top-level boxes, PNM raster length, FLAC via flac -t).
- `decodes`: the standard decoder must accept the output. Compared with the source:
  a source the decoder already rejects gives NOT CHECKED, not a pass.
- `tags`: exiftool reads every group. A name in the deny list (GPS, make, model,
  dates, author, encoder, XMP, IPTC and similar) must not carry a value. Zero and
  blank values are fields the cleaner zeroed. A few fixed structural names are
  allow-listed in `scripts/gates/gates.py` with a reason next to each.
- `canary`: plant a unique string in a copy and check it is gone, raw and inside
  zlib or gzip streams. Used by unit tests that plant text directly.

Gate self-test: `scripts/verify.sh gates` feeds deliberately bad outputs (one changed
pixel, text left in a comment, bytes after IEND, a truncated PNG) to the gates. Each
must fail. CI runs it on every push.

## Cleanup

The runner works in a temporary directory and removes it on exit. Do not leave
copies of corpus files in the repository. `.corpus/` is git-ignored; never commit
corpus files, because they can carry real names and locations.

## Helpers

- `scripts/gates/gates.py` runs one gate: `same`, `canary`, `tags`, `recover`, `decodes`.
- `scripts/gates/corpus.py` runs the cleaner and all gates over a directory.
- `scripts/gates/selftest.py` is the bad-output self-test.
- `scripts/verify.sh` is the entry point for all of the above.

## Format notes

Per format family, the features, bounds and known limits are in
`.claude/skills/verify-mediaclean/features/`. Read the file for the family you change
before you change it.

## Mutation checks

A test that passes on the broken code is worth nothing. Before a release, break one
removal or one bounds check on a scratch copy, run `go test ./clean`, and check that
at least one test fails. Record the change and the test in `docs/decisions.tsv`. A
change that no test catches is a missing test: add one before the release.

## Formal check

`clean/iso_layout_test.go` (TestPlanPayloadBoundedExhaustive) checks the step that
moves kept MP4 and MOV chunks into the new media data. It is a bounded check, not a
proof: media data up to 8 bytes, one or two spans, up to three chunks, every offset
and size that fits, every order. Its three properties are stated in the test. It does
not check the rebuilt sample tables or the offsets written into moov; those are covered
by the file-level tests and the corpus.
