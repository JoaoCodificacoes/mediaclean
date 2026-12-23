#!/usr/bin/env python3
# Times the HTTP fallback: median and p95 per call at a given concurrency.
# Usage: svc_bench.py URL FILE CONCURRENCY CALLS
import sys, time, statistics, urllib.request, concurrent.futures as cf
url, path, conc, calls = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
data = open(path, "rb").read()
def one(_):
    t = time.perf_counter()
    req = urllib.request.Request(url + "/v1/clean", data=data, method="POST")
    with urllib.request.urlopen(req, timeout=600) as r:
        body = r.read()
    return (time.perf_counter() - t) * 1000, len(body)
t0 = time.perf_counter()
with cf.ThreadPoolExecutor(conc) as ex:
    res = list(ex.map(one, range(calls)))
total = (time.perf_counter() - t0) * 1000
ms = sorted(r[0] for r in res)
print(f"service file={path.split('/')[-1]} conc={conc} calls={calls} median_ms={statistics.median(ms):.1f} p95_ms={ms[int(len(ms)*0.95)-1 if len(ms)>1 else 0]:.1f} total_ms={total:.1f}")
