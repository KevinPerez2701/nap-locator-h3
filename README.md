# nap-locator-h3

Finds the closest fiber access point (NAP) with a free port for a new customer, using
[H3](https://h3geo.org/), Uber's hexagonal grid, as the spatial index.

It is the question an FTTH installer asks before every install, and the same shape as
"closest available driver to this rider": many points that move or change state, many
queries, and an answer needed in microseconds.

The NAP positions come from a real FTTH distribution network I designed in Barquisimeto,
Venezuela: 281 NAPs on one cable, grouped by the 7 fiber buffers (tube colours) that feed
them. `data/anonymize_kml.py` publishes them anonymized: every point moves up to 10 m, names
become `<buffer>-<number>`, and free ports are simulated (about one in five NAPs is full).
The original map is not in the repository. Tests and benchmarks use their own random data.

![Free ports per H3 cell on the anonymized network, with a query and its nearest free NAP](docs/coverage.png)

Live on Cloud Run: [interactive map](https://nap-locator-h3-1065826013549.us-central1.run.app/) · [nearest free NAP](https://nap-locator-h3-1065826013549.us-central1.run.app/nearest?lat=10.0377&lng=-69.3146) · [coverage GeoJSON](https://nap-locator-h3-1065826013549.us-central1.run.app/coverage)

## How it works

Every NAP is stored in the H3 cell (resolution 9, about 0.1 km²) that contains it. A query
looks at the customer's cell, then ring 1 around it, then ring 2, and so on.

Stopping at the first ring with a hit is wrong: a NAP just across the edge of the
customer's cell can be closer than one at the far side of it. Before each ring the index
computes the smallest distance any point of that ring could have (distance to the cell
centre minus the cell's radius) and stops only when that bound is larger than the best
match found so far. Anything outside the ring has to cross it, so the bound covers the
rest of the search too.

`TestNearestAcrossCellEdge` builds that exact case, and `TestNearestMatchesBruteForce`
checks 1,500 random queries against a scan of every NAP. Replacing the bound with
"stop at the first hit" makes both fail.

Port updates take a write lock and queries share a read lock (`sync.RWMutex`);
`go test -race` runs installs and lookups concurrently.

## Numbers

100,000 random NAPs spread over 30 km, one query (`go test -bench . ./internal/locator`, Apple M5 Pro):

| Method       | Time per query |
|--------------|----------------|
| H3 ring search | 8.9 µs |
| Scan of every NAP | 1,426 µs |

## API

| Method | Path | Does |
|--------|------|------|
| GET | `/nearest?lat=10.0377&lng=-69.3146&max_km=2` | Closest NAP with a free port (`max_km` up to 20, default 2) |
| GET | `/nearest?...&debug=1` | Same, plus every ring searched: its hexagons, its distance bound, NAPs checked, and why the search stopped |
| GET | `/naps` | Every NAP, for drawing |
| PUT | `/naps/{id}/ports` with `{"ports_free": 3}` | Record an install or a disconnection |
| GET | `/` | Map: click anywhere to find the nearest free NAP; "Show search" draws the rings it searched |
| GET | `/coverage` | GeoJSON hexagons with NAPs and free ports per cell |
| GET | `/health` | Liveness (not `/healthz`: Cloud Run reserves paths ending in `z`) |

```bash
go run ./cmd/server                       # listens on :8080, or $PORT
curl 'localhost:8080/nearest?lat=10.0377&lng=-69.3146'
go test -race ./...
python3 scripts/smoke.py                  # 13 end-to-end checks against the live service
python3 data/anonymize_kml.py network.kml > data/naps.json   # from a My Maps KML export
```

The Dockerfile builds a static binary on a distroless image (about 15 MB). Deploy with
`gcloud run deploy nap-locator-h3 --source . --region us-central1 --allow-unauthenticated`.

## Layout

```
cmd/server/          HTTP handlers and GeoJSON output
internal/locator/    the H3 index, ring search, tests and benchmarks
data/                anonymized network data and the script that made it (Python, stdlib)
```
