"""Turn a Google My Maps KML export of an FTTH network into data/naps.json, anonymized.

The positions come from a real distribution network I designed. To publish them:
- each point moves up to MAX_SHIFT_M metres in a random direction, so the
  network keeps its real shape and no NAP lands somewhere that makes no sense;
- NAP names are replaced by "<buffer colour>-<number>" (the buffer is the fiber
  tube colour, a standard code, not company data);
- free ports are simulated, because the map does not record them.

The KML itself is not in the repository.

Usage: python3 data/anonymize_kml.py network.kml > data/naps.json
"""

import json
import math
import random
import sys
import xml.etree.ElementTree as ET

MAX_SHIFT_M = 10
PORTS_PER_NAP = 16
KML = {"k": "http://www.opengis.net/kml/2.2"}
BUFFERS = {"AZ": "BLUE", "NA": "ORANGE", "VE": "GREEN", "MA": "BROWN", "GR": "SLATE", "BL": "WHITE", "RO": "RED"}


def shift(lat: float, lng: float, rng: random.Random) -> tuple[float, float]:
    metres = MAX_SHIFT_M * math.sqrt(rng.random())  # uniform over the disc
    angle = rng.uniform(0, 2 * math.pi)
    dlat = metres * math.cos(angle) / 111_320
    dlng = metres * math.sin(angle) / (111_320 * math.cos(math.radians(lat)))
    return lat + dlat, lng + dlng


def anonymize(kml_path: str, seed: int = 27) -> list[dict]:
    rng = random.Random(seed)
    placemarks = ET.parse(kml_path).getroot().findall(".//k:Placemark", KML)
    rng.shuffle(placemarks)  # numbering must not follow the original order
    counters: dict[str, int] = {}
    naps = []
    for p in placemarks:
        lng, lat = (float(v) for v in p.findtext(".//k:coordinates", "", KML).split(",")[:2])
        code = next(d.findtext("k:value", "", KML) for d in p.findall(".//k:Data", KML) if d.get("name") == "Buffer")
        buffer = BUFFERS[code]
        counters[buffer] = counters.get(buffer, 0) + 1
        lat, lng = shift(lat, lng, rng)
        naps.append({
            "id": f"{buffer}-{counters[buffer]:03d}",
            "feeder": buffer,
            "lat": round(lat, 6),
            "lng": round(lng, 6),
            "ports_total": PORTS_PER_NAP,
            # About one NAP in five is full, as in a mature network.
            "ports_free": 0 if rng.random() < 0.2 else rng.randint(1, PORTS_PER_NAP),
        })
    return sorted(naps, key=lambda n: n["id"])


if __name__ == "__main__":
    naps = anonymize(sys.argv[1])
    assert len({n["id"] for n in naps}) == len(naps), "NAP ids must be unique"
    json.dump(naps, sys.stdout, indent=1)
    sys.stdout.write("\n")
