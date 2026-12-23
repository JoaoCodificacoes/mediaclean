#!/usr/bin/env python3
# Times the native mediaclean command: wall time per run and peak resident memory of its children.
# Usage: native.py CLI FILE RUNS
import os, resource, shutil, subprocess, sys, time, statistics, tempfile
cli, src, n = sys.argv[1], sys.argv[2], int(sys.argv[3])
work = tempfile.mkdtemp()
base = os.path.basename(src)
ts = []
for i in range(n):
    dst = os.path.join(work, base)
    shutil.copy(src, dst)
    t = time.perf_counter()
    r = subprocess.run([cli, "--json", dst], capture_output=True)
    ts.append((time.perf_counter() - t) * 1000)
    out = os.path.join(work, os.path.splitext(base)[0] + ".cleaned" + os.path.splitext(base)[1])
    if r.returncode != 0 or not os.path.exists(out):
        print("FAILED", r.returncode, r.stderr[:200]); sys.exit(1)
    os.remove(out); os.remove(dst)
ru = resource.getrusage(resource.RUSAGE_CHILDREN)
ts.sort()
print(f"native n={n} median_ms={statistics.median(ts):.1f} min_ms={ts[0]:.1f} max_rss_mb={ru.ru_maxrss/1024:.1f} (max over all children)")
shutil.rmtree(work)
