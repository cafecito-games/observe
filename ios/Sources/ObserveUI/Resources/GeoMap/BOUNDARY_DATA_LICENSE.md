# Bundled Geographic Boundary Data License & Provenance

The offline vector boundary catalog bundled at `boundaries_v1.json` is derived exclusively from
**Natural Earth** vector datasets, which are dedicated to the **Public Domain**.

## Upstream Sources

- **Dataset:** Natural Earth Vector `v5.1.2` (`nvkelso/natural-earth-vector`)
- **License:** Public Domain (<https://www.naturalearthdata.com/about/terms-of-use/>)
  > Made with Natural Earth. Free vector and raster map data @ naturalearthdata.com.
  > All versions of Natural Earth raster + vector map data found on this website are in the public
  > domain. You may use the maps in any manner, including modifying the content and design,
  > electronic dissemination, and offset printing.
- **Files used:**
  - `ne_110m_admin_0_countries.geojson` (Admin 0 countries for `world` and `europe` scopes,
    excluding Antarctica `AQ` so inhabited land fills the viewport).
  - `ne_50m_admin_0_countries.geojson` (supplemental geometry for small ISO 3166-1 alpha-2
    countries and territories omitted at 1:110m scale: `AD`, `BB`, `BH`, `BM`, `FO`, `GG`, `GI`,
    `HK`, `IM`, `JE`, `KY`, `LI`, `MC`, `MO`, `MT`, `MU`, `MV`, `SG`, `SM`, `VA`).
  - `ne_110m_admin_1_states_provinces.geojson` filtered to `iso_a2 == "US"` (all 50 US states plus
    District of Columbia `US-DC` for the `us_states` scope).

## Processing, Projection & Simplification

All geometry is pre-projected into normalized top-left `[0, 1] × [0, 1 / aspect_ratio]` viewport
coordinates so `ObserveUI` renders maps strictly offline with zero runtime projection cost, zero
network calls, and zero MapKit tile requests:

- **`world` (`ISO-3166-1-alpha-2`):** Tom Patterson's Natural Earth pseudocylindrical projection;
  Antarctica (`AQ`) excluded; Douglas-Peucker simplification tolerance `0.0012` in normalized space;
  4 decimal places.
- **`europe` (`ISO-3166-1-alpha-2`):** Lambert Azimuthal Equal-Area centered at `(12°E, 53°N)`,
  clipped to longitude `[-25°, 45°]` and latitude `[34°, 71.5°]`; Douglas-Peucker tolerance
  `0.0015`; 4 decimal places.
- **`us_states` (`ISO-3166-2:US`):** Albers Equal-Area Conic (`29.5°N`, `45.5°N`, central meridian
  `96°W`, origin `37.5°N`) for the 48 contiguous states and `US-DC`, plus scaled inset frames for
  Alaska (`US-AK`) and Hawaii (`US-HI`) placed in the lower-left margin; Douglas-Peucker tolerance
  `0.0012`; 4 decimal places.
- Small regions whose simplified ring collapses below tolerance (e.g., `SG`, `MT`, `US-DC`) retain
  a small closed diamond polygon centered at their projected coordinates so they remain visible and
  selectable.
- Canonical codes use Natural Earth's `ISO_A2_EH` (falling back to `ISO_A2`) for countries so
  `FR`, `NO`, `TW`, and `XK` resolve cleanly, and `iso_3166_2` for US subdivisions.

## Catalog Metadata

- `schema_version`: `1`
- `dataset_version`: `natural-earth-5.1.2-observe-v1`
- `license`: `Public Domain (Natural Earth)`
