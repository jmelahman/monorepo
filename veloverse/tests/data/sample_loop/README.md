# Synthetic sample loop fixture

Completely made-up data (no real OpenStreetMap, USGS, or NYC Open Data downloads) around an
arbitrary fictional origin `(40.0000, -74.0000)` used by `scripts/test_osm_to_world.py`:

- `roads.osm`: ~1.6 km closed counterclockwise rectangular-rounded loop with `oneway=yes` and
  `oneway=-1` ways, a `bridge=yes` segment, a `tunnel=yes`/`layer=-1` underpass segment, a loop
  way (`East Drive`, way 102) passing straight through a mid-way node (`11`) shared with a side
  street (way 110), a bidirectional spur path (way 109), a standalone `natural=water` pond, and a
  `type=multipolygon` water relation (`Sample Reservoir`) with fragmented `outer` ways and an
  `inner` island ring.
- `dem.asc`: synthetic ESRI ASCII Grid (61×61, 15 m cells) with a gentle hill (~22 m peak), a
  deep -18 m trench beneath the bridge way, and a +22 m overpass deck spike above the tunnel way.
- `buildings.geojson`: two synthetic building footprint polygons with `HEIGHTROOF` in feet.
