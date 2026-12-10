"""Generate a synthetic set of fiber access points (NAPs) around Barquisimeto.

Every NAP is invented: feeders get a random centre near the city and their
NAPs are scattered around it. The output has the shape of a real FTTH
inventory without containing any real network data.

Usage: python3 data/generate_naps.py [count] > data/naps.json
"""

import json
import random
import sys

CITY_LAT, CITY_LNG = 10.0678, -69.3474  # Barquisimeto city centre
FEEDERS = 24
PORTS_PER_NAP = 16
KM_PER_DEG = 111.32


def generate(count: int, seed: int = 27) -> list[dict]:
    rng = random.Random(seed)
    centres = [
        (CITY_LAT + rng.gauss(0, 4) / KM_PER_DEG, CITY_LNG + rng.gauss(0, 4) / KM_PER_DEG)
        for _ in range(FEEDERS)
    ]
    naps = []
    for i in range(count):
        feeder = i % FEEDERS
        lat, lng = centres[feeder]
        naps.append({
            "id": f"F{feeder + 1:02d}-N{i // FEEDERS + 1:03d}",
            "feeder": f"F{feeder + 1:02d}",
            "lat": round(lat + rng.gauss(0, 0.6) / KM_PER_DEG, 6),
            "lng": round(lng + rng.gauss(0, 0.6) / KM_PER_DEG, 6),
            "ports_total": PORTS_PER_NAP,
            # About one NAP in five is full, as in a mature network.
            "ports_free": 0 if rng.random() < 0.2 else rng.randint(1, PORTS_PER_NAP),
        })
    return naps


if __name__ == "__main__":
    n = int(sys.argv[1]) if len(sys.argv) > 1 else 2400
    naps = generate(n)
    assert len({nap["id"] for nap in naps}) == n, "NAP ids must be unique"
    json.dump(naps, sys.stdout, indent=1)
    sys.stdout.write("\n")
