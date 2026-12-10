"""End-to-end smoke test against a running nap-locator-h3 service (stdlib only).

Usage: python3 scripts/smoke.py [base_url]   (default: the live Cloud Run service)
It changes one NAP's free ports and always restores them.
"""
import json
import math
import random
import sys
import urllib.error
import urllib.request

BASE = (sys.argv[1] if len(sys.argv) > 1 else "https://nap-locator-h3-1065826013549.us-central1.run.app").rstrip("/")
results = []


def call(method, path, body=None):
    req = urllib.request.Request(BASE + path, method=method,
                                 data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"null")


def check(name, ok, detail=""):
    results.append(ok)
    print(("PASS " if ok else "FAIL ") + name + (f"  [{detail}]" if detail else ""))


def km(a, b):
    la1, lo1, la2, lo2 = map(math.radians, (a[0], a[1], b[0], b[1]))
    h = math.sin((la2 - la1) / 2) ** 2 + math.cos(la1) * math.cos(la2) * math.sin((lo2 - lo1) / 2) ** 2
    return 6371.007180918475 * 2 * math.asin(math.sqrt(h))  # H3 earth radius


def inside(pt, poly):  # ray casting on [lat, lng] outlines; fine at city scale
    y, x = pt
    hit = False
    for (y1, x1), (y2, x2) in zip(poly, poly[1:] + poly[:1]):
        if (y1 > y) != (y2 > y) and x < (x2 - x1) * (y - y1) / (y2 - y1) + x1:
            hit = not hit
    return hit


def brute(naps, q, max_km=5):
    free = [n for n in naps if n["ports_free"] > 0]
    best = min(free, key=lambda n: km(q, (n["lat"], n["lng"])))
    d = km(q, (best["lat"], best["lng"]))
    return (best, d) if d <= max_km else (None, None)


status, _ = call("GET", "/health")
check("health responds", status == 200)
status, naps = call("GET", "/naps")
check("all 281 NAPs listed", status == 200 and len(naps) == 281, f"{len(naps)} NAPs")

# 1. Click right on a NAP with free ports: it must be the answer, at ~0 m.
n0 = next(n for n in naps if n["ports_free"] > 0)
status, r = call("GET", f"/nearest?lat={n0['lat']}&lng={n0['lng']}")
check("click on a NAP returns that NAP", status == 200 and r["nap"]["id"] == n0["id"] and r["distance_km"] < 0.001,
      f"{r['nap']['id']} at {r['distance_km'] * 1000:.1f} m")

# 2. The cell-edge case on real data: the query's own cell has a free NAP, but the
#    nearest one is in a neighbouring cell. Find such a point, then check the answer.
rng = random.Random(7)
lats, lngs = [n["lat"] for n in naps], [n["lng"] for n in naps]
edge = None
for _ in range(3000):
    q = (rng.uniform(min(lats), max(lats)), rng.uniform(min(lngs), max(lngs)))
    status, r = call("GET", f"/nearest?lat={q[0]}&lng={q[1]}&max_km=5&debug=1")
    if status != 200 or "nap" not in r:
        continue
    origin = r["search"]["rings"][0]["cells"][0]
    own_free = [n for n in naps if n["ports_free"] > 0 and inside((n["lat"], n["lng"]), origin)]
    if own_free and not inside((r["nap"]["lat"], r["nap"]["lng"]), origin):
        edge = (q, r, own_free)
        break
if edge:
    q, r, own_free = edge
    closest_own = min(km(q, (n["lat"], n["lng"])) for n in own_free)
    check("edge case: neighbour beats a NAP in the query's own cell",
          r["distance_km"] < closest_own,
          f"answer {r['nap']['id']} {r['distance_km'] * 1000:.0f} m in a neighbour cell; "
          f"best in own cell {closest_own * 1000:.0f} m; query {q[0]:.6f},{q[1]:.6f}")
else:
    check("edge case found in 3000 tries", False)

# 3. Far from the network: nothing within the default 2 km.
status, r = call("GET", "/nearest?lat=10.2&lng=-69.3146")
check("far away returns 404", status == 404, r.get("error", ""))

# 4. Live property test: 200 random queries agree with a scan of /naps.
bad = 0
for _ in range(200):
    q = (rng.uniform(min(lats) - 0.01, max(lats) + 0.01), rng.uniform(min(lngs) - 0.01, max(lngs) + 0.01))
    status, r = call("GET", f"/nearest?lat={q[0]}&lng={q[1]}&max_km=5")
    want, wd = brute(naps, q)
    got = r.get("distance_km") if status == 200 else None
    if (want is None) != (got is None) or (got is not None and abs(got - wd) > 1e-6):
        bad += 1
check("200 random queries match brute force", bad == 0, f"{bad} mismatches")

# 5. Fill the answer's ports: the next query must move to another NAP; then restore.
q = (n0["lat"], n0["lng"])
try:
    status, r = call("PUT", f"/naps/{n0['id']}/ports", {"ports_free": 0})
    check("PUT marks the NAP full", status == 200 and r["ports_free"] == 0)
    status, r = call("GET", f"/nearest?lat={q[0]}&lng={q[1]}")
    want, wd = brute([dict(n, ports_free=0) if n["id"] == n0["id"] else n for n in naps], q)
    check("after it is full, the search moves on to the next nearest",
          status == 200 and r["nap"]["id"] != n0["id"] and abs(r["distance_km"] - wd) < 1e-6,
          f"now {r['nap']['id']} at {r['distance_km'] * 1000:.0f} m")
finally:  # always put the live data back
    status, r = call("PUT", f"/naps/{n0['id']}/ports", {"ports_free": n0["ports_free"]})
check("restore the original free ports", status == 200 and r["ports_free"] == n0["ports_free"])

# 6. Input validation.
check("bad latitude -> 400", call("GET", "/nearest?lat=abc&lng=1")[0] == 400)
check("max_km above 20 -> 400", call("GET", "/nearest?lat=10&lng=-69&max_km=50")[0] == 400)
check("more free ports than total -> 422", call("PUT", f"/naps/{n0['id']}/ports", {"ports_free": 17})[0] == 422)
check("unknown NAP -> 404", call("PUT", "/naps/NOPE-001/ports", {"ports_free": 1})[0] == 404)

print(f"\n{sum(results)}/{len(results)} passed")

sys.exit(0 if all(results) else 1)
