#!/usr/bin/env python3
"""Compares the Java package with the native mediaclean command.

For each file: the CLI cleans a copy (--json); CliGate (the in-process Java cleaner)
cleans the same bytes. The gate passes when the cleaned bytes
are identical, the reports are equal (values are off, as in the CLI default), and
a refusal maps to the same exception class as the CLI's error text.

Usage:
  gate_cli.py --cli BIN --test-classes DIR --classes DIR --deps FILE --work DIR FILE...

--test-classes is target/test-classes (CliGate) and --classes is target/classes.
Needs java on PATH.
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile

ERROR_CLASSES = [
    ("unsupported format", "UnsupportedFormatException"),
    ("malformed file", "MalformedFileException"),
    ("encrypted content", "EncryptedFileException"),
    ("limit exceeded", "LimitExceededException"),
]


def cli_error_class(stderr: str) -> str:
    for needle, cls in ERROR_CLASSES:
        if needle in stderr:
            return cls
    return "Other:" + stderr.strip().splitlines()[-1][:120] if stderr.strip() else "Other"


def norm_findings(fs):
    # The CLI prints null for an empty list, and Java prints []: treat them alike.
    return [(f.get("Kind"), f.get("Location"), f.get("Count"), f.get("Value", "")) for f in (fs or [])]


def norm_report(rep):
    return (rep.get("Format"), norm_findings(rep.get("Removed")), norm_findings(rep.get("Kept")))


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--cli", required=True)
    ap.add_argument("--test-classes", required=True)
    ap.add_argument("--classes", required=True)
    ap.add_argument("--work", required=True)
    ap.add_argument("--deps", required=True, help="file with the Maven runtime class path (dependency:build-classpath)")
    ap.add_argument("files", nargs="+")
    a = ap.parse_args()

    os.makedirs(a.work, exist_ok=True)
    java_out = os.path.join(a.work, "java")
    shutil.rmtree(java_out, ignore_errors=True)
    with open(a.deps) as f:
        cp = os.pathsep.join([a.test_classes, a.classes, f.read().strip()])
    run = subprocess.run(
        ["java", "-cp", cp, "io.github.joaocodificacoes.mediaclean.CliGate", java_out, *a.files],
        capture_output=True, text=True)
    if run.returncode != 0:
        print("CliGate failed:", run.stderr[-2000:])
        return 1

    identical = refused_same = failed = 0
    for i, src in enumerate(a.files):
        base = os.path.join(java_out, str(i))
        name = os.path.basename(src)
        tmp = tempfile.mkdtemp(dir=a.work)
        dst = os.path.join(tmp, name)
        shutil.copy(src, dst)
        cli = subprocess.run([a.cli, "--json", dst], capture_output=True, text=True)
        stem, ext = os.path.splitext(name)
        cleaned = os.path.join(tmp, stem + ".cleaned" + ext)
        java_err = open(base + ".err").read().strip() if os.path.exists(base + ".err") else None

        if cli.returncode == 0 and os.path.exists(cleaned):
            with open(cleaned, "rb") as f:
                cli_bytes = f.read()
            cli_json = json.loads(cli.stdout)["report"]
            if java_err is not None:
                print(f"FAIL {name}: CLI cleaned, Java threw {java_err}")
                failed += 1
            else:
                with open(base + ".bin", "rb") as f:
                    java_bytes = f.read()
                java_json = json.load(open(base + ".json"))
                ok = cli_bytes == java_bytes and norm_report(cli_json) == norm_report(java_json)
                if ok:
                    identical += 1
                else:
                    failed += 1
                    why = []
                    if cli_bytes != java_bytes:
                        why.append(f"bytes differ ({len(cli_bytes)} vs {len(java_bytes)})")
                    if norm_report(cli_json) != norm_report(java_json):
                        why.append("report differs")
                    print(f"FAIL {name}: " + "; ".join(why))
        else:
            cli_cls = cli_error_class(cli.stderr)
            if java_err is None:
                failed += 1
                print(f"FAIL {name}: CLI refused ({cli_cls}), Java cleaned")
            elif cli_cls != java_err:
                failed += 1
                print(f"FAIL {name}: CLI {cli_cls}, Java {java_err}")
            else:
                refused_same += 1
        shutil.rmtree(tmp, ignore_errors=True)

    print(f"files={len(a.files)} identical={identical} refused_same_class={refused_same} failed={failed}")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
