"""Build static/world.json from Natural Earth's admin-0 countries.

Usage: python3 world.py ne_110m_admin_0_countries.geojson ne_50m_admin_0_countries.geojson > ../static/world.json

The 1:110m shapes draw the map; the 1:50m label points give a position to the
small countries the 1:110m set leaves out. Everything is projected here (Natural
Earth projection, Antarctica dropped) so the page only draws paths and dots.
Natural Earth is in the public domain.
"""
import json, math, sys

W, H = 1000.0, 470.0
SCALE = W / (2 * 2.7355)
TOP = 84.0  # latitude at the top edge
BOTTOM = -57.0


def proj(lon, lat):
    l, p = math.radians(lon), math.radians(lat)
    p2 = p * p
    p4 = p2 * p2
    x = l * (0.8707 - 0.131979 * p2 + p4 * (-0.013791 + p4 * (0.003971 * p2 - 0.001529 * p4)))
    y = p * (1.007226 + p2 * (0.015085 + p4 * (-0.044475 + 0.028874 * p2 - 0.005916 * p4)))
    return x, y


_, ytop = proj(0, TOP)
_, ybot = proj(0, BOTTOM)
K = min(SCALE, H / (ytop - ybot))


def xy(lon, lat):
    x, y = proj(lon, lat)
    return round(W / 2 + x * K, 1), round((ytop - y) * K, 1)


def iso(p):
    c = p.get("ISO_A2_EH") or p.get("ISO_A2")
    return c if c and c != "-99" and len(c) == 2 else None


def ring(r):
    pts, last = [], None
    for lon, lat in r:
        q = xy(lon, max(lat, BOTTOM - 3))
        if q != last:
            pts.append(q)
            last = q
    if len(pts) < 3:
        return ""
    return "M" + "L".join(f"{x:g},{y:g}" for x, y in pts) + "Z"


def main():
    small = json.load(open(sys.argv[1]))
    big = json.load(open(sys.argv[2]))
    shapes, centres, names = [], {}, {}
    for f in big["features"]:
        p = f["properties"]
        c = iso(p)
        if c and c != "AQ":
            centres[c] = list(xy(p["LABEL_X"], p["LABEL_Y"]))
            names[c] = {"US": "United States"}.get(c, p["NAME"])
    for f in small["features"]:
        p = f["properties"]
        c = iso(p) or ""
        if c == "AQ":
            continue
        g = f["geometry"]
        polys = g["coordinates"] if g["type"] == "MultiPolygon" else [g["coordinates"]]
        d = "".join(ring(r) for poly in polys for r in poly)
        if d:
            shapes.append({"iso": c, "d": d})
    json.dump({"w": W, "h": H, "shapes": shapes, "centres": centres, "names": names},
              sys.stdout, separators=(",", ":"), sort_keys=True)


main()
