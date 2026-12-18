"use client";

import SpatialLayers from "./SpatialLayers";
import type { GeoJSONSource, Map as MapLibreMap } from "maplibre-gl";
import { useEffect, useMemo, useRef, useState } from "react";

type Coverage = {
  sourceId: string;
  municipality: string;
  recordCount: number;
  geocodedCount: number;
  missingCoordinateCount: number;
  partialCoordinateCount: number;
  invalidCoordinateCount: number;
  lowConfidenceGeocodedCount: number;
  spatialValidationFailureCount: number;
  averageConfidence: number | null;
};
type CoverageSummary = Omit<Coverage, "sourceId" | "municipality">;
type GeoPoint = {
  sourceId: string;
  municipality: string;
  category: string | null;
  status: string | null;
  issuanceDate: string | null;
  confidence: number | null;
  violationCount: number;
  aggregateCount?: number;
  longitude: number;
  latitude: number;
};
type GeographyData = {
  observedAt: string;
  summary: CoverageSummary;
  sources: Coverage[];
  points: GeoPoint[];
  pointCount: number;
  pointsReturned: number;
  truncated: boolean;
  aggregated: boolean;
  aggregationMode: string;
  jurisdictionAssessment: string;
  boundaryNote: string;
};
type MapMode =
  | "record-density"
  | "confidence"
  | "category"
  | "validation-failures"
  | "coordinate-quality"
  | "source-coverage";
const modes: Array<[MapMode, string]> = [
  ["record-density", "Record density"],
  ["confidence", "Confidence"],
  ["category", "Permit category"],
  ["validation-failures", "Validation findings"],
  ["coordinate-quality", "Coordinate quality"],
  ["source-coverage", "Source coverage"],
];
const EMPTY_POINTS: GeoPoint[] = [];
const palette = [
  "#46c7a5",
  "#81b8eb",
  "#e9b96d",
  "#e27e8b",
  "#a78fe0",
  "#78c8d0",
  "#ed9561",
];
const number = (value: number) => new Intl.NumberFormat("en-US").format(value);
const date = (value?: string | null) =>
  value
    ? new Intl.DateTimeFormat(undefined, { dateStyle: "medium" }).format(
        new Date(value),
      )
    : "Not recorded";

function colorExpression(mode: MapMode, sources: Coverage[]): unknown {
  if (mode === "confidence")
    return [
      "interpolate",
      ["linear"],
      ["coalesce", ["get", "confidence"], 0],
      0,
      "#e46e6e",
      50,
      "#e8bc69",
      100,
      "#48c7a4",
    ];
  if (mode === "validation-failures")
    return [
      "interpolate",
      ["linear"],
      ["get", "violationCount"],
      0,
      "#45c7a3",
      1,
      "#e8bd69",
      4,
      "#e16f70",
    ];
  if (mode === "source-coverage")
    return [
      "match",
      ["get", "sourceId"],
      ...sources.flatMap((source, index) => [
        source.sourceId,
        palette[index % palette.length],
      ]),
      "#82929e",
    ];
  if (mode === "category")
    return [
      "match",
      ["get", "category"],
      "New construction",
      "#46c7a5",
      "Addition and expansion",
      "#81b8eb",
      "Renovation and alteration",
      "#e9b96d",
      "Demolition",
      "#e27e8b",
      "Electrical",
      "#a78fe0",
      "Plumbing",
      "#78c8d0",
      "Mechanical and HVAC",
      "#ed9561",
      "Roofing",
      "#66b983",
      "Foundation",
      "#d779c5",
      "Fire protection",
      "#d2aa68",
      "Signage",
      "#6e9bd6",
      "Change of use",
      "#ba8bde",
      "Zoning",
      "#e58263",
      "Other",
      "#a78fe0",
      "Unclassified",
      "#82929e",
      "#8c9da6",
    ];
  return "#46c7a5";
}

export default function GeographicCoverage() {
  const [data, setData] = useState<GeographyData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [mapError, setMapError] = useState("");
  const [renderedFeatureCount, setRenderedFeatureCount] = useState(0);
  const [sourceId, setSourceId] = useState("");
  const [bbox, setBbox] = useState("");
  const [zoom, setZoom] = useState(0);
  const [mode, setMode] = useState<MapMode>("record-density");
  const [refresh, setRefresh] = useState(0);
  const [mapReady, setMapReady] = useState(false);
  const [spatialLayer, setSpatialLayer] = useState<"map" | "points" | "cells">("points");
  const mapElement = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<MapLibreMap | null>(null);
  const bboxRef = useRef("");
  const zoomRef = useRef(0);
  const geojsonRef = useRef<unknown>({
    type: "FeatureCollection",
    features: [],
  });
  const modeRef = useRef<MapMode>(mode);
  const sourcesRef = useRef<Coverage[]>([]);
  const fitToDataRef = useRef(true);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    const query = new URLSearchParams();
    if (sourceId) query.set("sourceId", sourceId);
    if (bbox) query.set("bbox", bbox);
    query.set("zoom", String(zoom));
    query.set("mode", mode);
    fetch(`/api/operations/geography?${query}`, { signal: controller.signal })
      .then(async (response) => {
        const payload = await response.json();
        if (!response.ok)
          throw new Error(
            payload.error || "Geographic coverage could not be loaded",
          );
        return payload as GeographyData;
      })
      .then(setData)
      .catch((reason) => {
        if (!controller.signal.aborted)
          setError(
            reason instanceof Error
              ? reason.message
              : "Geographic coverage could not be loaded",
          );
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [sourceId, bbox, zoom, mode, refresh]);
  const geojson = useMemo(
    () => ({
      type: "FeatureCollection" as const,
      features: (data?.points || []).map((point) => ({
        type: "Feature" as const,
        geometry: {
          type: "Point" as const,
          coordinates: [point.longitude, point.latitude],
        },
        properties: { ...point },
      })),
    }),
    [data?.points],
  );
  geojsonRef.current = geojson;
  modeRef.current = mode;
  sourcesRef.current = data?.sources || [];
  useEffect(() => {
    if (!mapElement.current) return;
    let disposed = false;
    let map: MapLibreMap | undefined;
    import("maplibre-gl")
      .then((maplibregl) => {
        if (disposed || !mapElement.current) return;
        maplibregl.setWorkerUrl(
          new URL(
            "maplibre-gl/dist/maplibre-gl-worker.mjs",
            import.meta.url,
          ).toString(),
        );
        const tiles =
          process.env.NEXT_PUBLIC_PERMITSIGNAL_MAP_TILES ||
          "https://tile.openstreetmap.org/{z}/{x}/{y}.png";
        const attribution =
          process.env.NEXT_PUBLIC_PERMITSIGNAL_MAP_ATTRIBUTION ||
          '© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap contributors</a>';
        map = new maplibregl.Map({
          container: mapElement.current,
          style: {
            version: 8,
            sources: {
              permitSignalBasemap: {
                type: "raster",
                tiles: [tiles],
                tileSize: 256,
                attribution,
              },
            },
            layers: [
              {
                id: "permitSignalBasemap",
                type: "raster",
                source: "permitSignalBasemap",
              },
            ],
          },
          center: [0, 0],
          zoom: 1,
          attributionControl: { compact: false },
          renderWorldCopies: false,
        });
        mapRef.current = map;
        map.on("error", (event) => {
          if (event.error) setMapError(event.error.message);
        });
        map.on("load", () => {
          if (!map) return;
          map.addSource("permitSignalPoints", {
            type: "geojson",
            data: geojsonRef.current as never,
            cluster: true,
            clusterRadius: 42,
            clusterMaxZoom: 11,
          });
          map.addLayer({
            id: "permitSignalClusters",
            type: "circle",
            source: "permitSignalPoints",
            filter: ["has", "point_count"],
            paint: {
              "circle-color": "#286c64",
              "circle-radius": [
                "step",
                ["get", "point_count"],
                16,
                25,
                21,
                100,
                27,
                500,
                33,
              ],
              "circle-stroke-color": "#9ce1d0",
              "circle-stroke-width": 1.4,
              "circle-opacity": 0.92,
            },
          });
          map.addLayer({
            id: "permitSignalClusterCount",
            type: "symbol",
            source: "permitSignalPoints",
            filter: ["has", "point_count"],
            layout: {
              "text-field": ["get", "point_count_abbreviated"],
              "text-font": ["Open Sans Semibold", "Arial Unicode MS Bold"],
              "text-size": 11,
            },
            paint: { "text-color": "#f3faf7" },
          });
          map.addLayer({
            id: "permitSignalPointsLayer",
            type: "circle",
            source: "permitSignalPoints",
            filter: ["!", ["has", "point_count"]],
            paint: {
              "circle-radius": [
                "interpolate",
                ["linear"],
                ["zoom"],
                4,
                [
                  "case",
                  [">", ["coalesce", ["get", "aggregateCount"], 0], 0],
                  [
                    "step",
                    ["get", "aggregateCount"],
                    6,
                    10,
                    10,
                    50,
                    16,
                    200,
                    23,
                    1000,
                    31,
                  ],
                  4,
                ],
                13,
                [
                  "case",
                  [">", ["coalesce", ["get", "aggregateCount"], 0], 0],
                  [
                    "step",
                    ["get", "aggregateCount"],
                    6,
                    10,
                    10,
                    50,
                    16,
                    200,
                    23,
                    1000,
                    31,
                  ],
                  7,
                ],
                17,
                [
                  "case",
                  [">", ["coalesce", ["get", "aggregateCount"], 0], 0],
                  [
                    "step",
                    ["get", "aggregateCount"],
                    6,
                    10,
                    10,
                    50,
                    16,
                    200,
                    23,
                    1000,
                    31,
                  ],
                  10,
                ],
              ],
              "circle-color": colorExpression(
                modeRef.current,
                sourcesRef.current,
              ) as never,
              "circle-stroke-color": "#e9fff8",
              "circle-stroke-width": 0.7,
              "circle-opacity": 0.88,
            },
          });
          map.addLayer({
            id: "permitSignalAggregateCount",
            type: "symbol",
            source: "permitSignalPoints",
            filter: [">", ["coalesce", ["get", "aggregateCount"], 0], 0],
            layout: {
              "text-field": ["to-string", ["get", "aggregateCount"]],
              "text-font": ["Open Sans Semibold", "Arial Unicode MS Bold"],
              "text-size": 10,
            },
            paint: { "text-color": "#f3faf7" },
          });
          map.on("idle", () => {
            if (
              map?.getLayer("permitSignalClusters") &&
              map.getLayer("permitSignalPointsLayer")
            )
              setRenderedFeatureCount(
                map.queryRenderedFeatures({
                  layers: ["permitSignalClusters", "permitSignalPointsLayer"],
                }).length,
              );
          });
          map.on("click", "permitSignalClusters", (event) => {
            const feature = event.features?.[0];
            if (!feature) return;
            const clusterId = feature.properties?.cluster_id;
            const source = map?.getSource("permitSignalPoints") as
              | GeoJSONSource
              | undefined;
            if (
              clusterId == null ||
              !source ||
              !feature.geometry ||
              feature.geometry.type !== "Point"
            )
              return;
            const center = feature.geometry.coordinates as [number, number];
            source
              .getClusterExpansionZoom(Number(clusterId))
              .then((zoom) =>
                map?.easeTo({
                  center,
                  zoom,
                }),
              )
              .catch(() => {});
          });
          map.on("mouseenter", "permitSignalPointsLayer", () => {
            map?.getCanvas().style.setProperty("cursor", "pointer");
          });
          map.on("mouseleave", "permitSignalPointsLayer", () => {
            map?.getCanvas().style.removeProperty("cursor");
          });
          map.on("click", "permitSignalPointsLayer", (event) => {
            const feature = event.features?.[0];
            if (
              !feature ||
              feature.geometry.type !== "Point" ||
              Number(feature.properties?.aggregateCount) > 0
            )
              return;
            const props = feature.properties || {};
            const card = document.createElement("div");
            card.className = "geo-popup";
            for (const [label, value] of [
              ["Municipality", props.municipality],
              ["Source", props.sourceId],
              ["Category", props.category || "Unclassified"],
              ["Issued", date(props.issuanceDate)],
              [
                "Confidence",
                props.confidence == null
                  ? "Not scored"
                  : `${Number(props.confidence).toFixed(1)} / 100`,
              ],
              ["Stored findings", String(props.violationCount)],
            ]) {
              const row = document.createElement("div");
              const heading = document.createElement("small");
              heading.textContent = label;
              const text = document.createElement("b");
              text.textContent = String(value);
              row.append(heading, text);
              card.append(row);
            }
            new maplibregl.Popup({ closeButton: true, maxWidth: "280px" })
              .setLngLat(feature.geometry.coordinates as [number, number])
              .setDOMContent(card)
              .addTo(map!);
          });
          setMapReady(true);
        });
        let moveTimer: ReturnType<typeof setTimeout> | undefined;
        map.on("moveend", () => {
          if (!map) return;
          const bounds = map.getBounds();
          const next = [
            bounds.getWest(),
            bounds.getSouth(),
            bounds.getEast(),
            bounds.getNorth(),
          ]
            .map((value) => value.toFixed(5))
            .join(",");
          const nextZoom = Math.floor(map.getZoom());
          if (next === bboxRef.current && nextZoom === zoomRef.current) return;
          if (moveTimer) clearTimeout(moveTimer);
          moveTimer = setTimeout(() => {
            bboxRef.current = next;
            zoomRef.current = nextZoom;
            setBbox(next);
            setZoom(nextZoom);
          }, 220);
        });
        map.on("remove", () => {
          if (moveTimer) clearTimeout(moveTimer);
        });
      })
      .catch((reason) => {
        if (!disposed)
          setError(
            reason instanceof Error
              ? reason.message
              : "Map renderer could not be loaded",
          );
      });
    return () => {
      disposed = true;
      setMapReady(false);
      mapRef.current?.remove();
      mapRef.current = null;
    };
  }, []);
  useEffect(() => {
    const map = mapRef.current;
    if (!map || !mapReady) return;
    const source = map.getSource("permitSignalPoints") as
      | GeoJSONSource
      | undefined;
    if (!source) return;
    source.setData(geojson as never);
    if (fitToDataRef.current && data?.points.length) {
      fitToDataRef.current = false;
      import("maplibre-gl").then((maplibregl) => {
        const activeMap = mapRef.current;
        if (!activeMap) return;
        const bounds = new maplibregl.LngLatBounds();
        for (const point of data.points)
          bounds.extend([point.longitude, point.latitude]);
        if (
          bounds.getNorthEast().lng === bounds.getSouthWest().lng &&
          bounds.getNorthEast().lat === bounds.getSouthWest().lat
        ) {
          const point = data.points[0];
          activeMap.jumpTo({
            center: [point.longitude, point.latitude],
            zoom: data.aggregated ? 4 : 14,
          });
        } else
          activeMap.fitBounds(bounds, {
            padding: 56,
            maxZoom: data.aggregated ? 6 : 13,
            duration: 0,
          });
      });
    }
  }, [geojson, mapReady, data?.points, data?.aggregated]);
  useEffect(() => {
    const map = mapRef.current;
    if (map && mapReady && map.getLayer("permitSignalPointsLayer"))
      map.setPaintProperty(
        "permitSignalPointsLayer",
        "circle-color",
        colorExpression(mode, data?.sources || []) as never,
      );
  }, [mode, mapReady, data?.sources]);
  function selectSource(next: string) {
    if (next === sourceId) return;
    fitToDataRef.current = true;
    bboxRef.current = "";
    zoomRef.current = 0;
    setBbox("");
    setZoom(0);
    setSourceId(next);
  }
  const summary = data?.summary;
  return (
    <div className="geo-workspace">
      <div className="geo-heading">
        <div>
          <div className="section-kicker">POSTGIS VERIFIED LOCATIONS</div>
          <h2>Geographic coverage</h2>
          <p>
            {data
              ? `Observed ${date(data.observedAt)} · map points come from canonical WGS84 coordinates that pass range validation.`
              : "Loading coordinate coverage from the operational database…"}
          </p>
        </div>
        <div className="geo-heading-tools">
          <label>
            Source
            <select
              value={sourceId}
              onChange={(event) => selectSource(event.target.value)}
            >
              <option value="">All sources</option>
              {(data?.sources || []).map((source) => (
                <option key={source.sourceId} value={source.sourceId}>
                  {source.municipality} · {source.sourceId}
                </option>
              ))}
            </select>
          </label>
          <button
            className="secondary"
            disabled={loading}
            onClick={() => setRefresh((value) => value + 1)}
          >
            ↻ Refresh
          </button>
        </div>
      </div>
      {(error || mapError) && (
        <div className="alert error">
          <span>!</span>
          {error || `Map renderer: ${mapError}`}
          <button
            onClick={() => {
              setMapError("");
              setRefresh((value) => value + 1);
            }}
          >
            Retry
          </button>
        </div>
      )}
      <div className="geo-metrics">
        <div>
          <small>CANONICAL PERMITS</small>
          <b>{summary ? number(summary.recordCount) : "—"}</b>
          <span>current stored records</span>
        </div>
        <div>
          <small>VERIFIED LOCATIONS</small>
          <b>{summary ? number(summary.geocodedCount) : "—"}</b>
          <span>
            {summary?.recordCount
              ? `${((100 * summary.geocodedCount) / summary.recordCount).toFixed(1)}% of records`
              : "no records yet"}
          </span>
        </div>
        <div>
          <small>MISSING COORDINATES</small>
          <b>{summary ? number(summary.missingCoordinateCount) : "—"}</b>
          <span>
            {summary
              ? `${number(summary.partialCoordinateCount)} partial pairs`
              : ""}
          </span>
        </div>
        <div>
          <small>INVALID COORDINATES</small>
          <b>{summary ? number(summary.invalidCoordinateCount) : "—"}</b>
          <span>out-of-range or unparsable pairs</span>
        </div>
        <div>
          <small>LOW CONFIDENCE POINTS</small>
          <b>{summary ? number(summary.lowConfidenceGeocodedCount) : "—"}</b>
          <span>score below 50 / 100</span>
        </div>
        <div>
          <small>SPATIAL FINDINGS</small>
          <b>{summary ? number(summary.spatialValidationFailureCount) : "—"}</b>
          <span>stored geo rule violations</span>
        </div>
      </div>
      <div className="geo-map-layout">
        <section className="geo-map-panel">
          <div className="geo-map-toolbar">
            <div>
              <div className="section-kicker">INTERACTIVE PERMIT LOCATIONS</div>
              <small>
                {data
                  ? `${number(data.pointsReturned)} ${data.aggregated ? "spatial cells" : "points"} representing ${number(data.pointCount)} verified records · ${number(renderedFeatureCount)} visible circles/clusters`
                  : "Waiting for map data"}
              </small>
            </div>
            <label>
              Spatial layer
              <select value={spatialLayer} onChange={e => setSpatialLayer(e.target.value as typeof spatialLayer)}>
                <option value="points">Deck points</option><option value="cells">Deck cells</option><option value="map">Map clusters</option>
              </select>
            </label>
            <label>
              Map mode
              <select
                value={mode}
                onChange={(event) => setMode(event.target.value as MapMode)}
              >
                {modes.map(([key, label]) => (
                  <option key={key} value={key}>
                    {label}
                  </option>
                ))}
              </select>
            </label>
          </div>
          {!loading &&
            data &&
            data.pointCount > 0 &&
            renderedFeatureCount === 0 &&
            mapReady &&
            !mapError && (
              <p className="alert error geo-render-warning">
                Verified points are available for this view, but MapLibre has
                not rendered any circles or clusters. Try refreshing the map.
              </p>
            )}
          <SpatialLayers map={mapRef.current} ready={mapReady} points={data?.points || EMPTY_POINTS} layer={spatialLayer} zoom={zoom} mode={mode} />
          <div className="geo-map-shell">
            <div className="geo-map-canvas" ref={mapElement} />
            {loading && (
              <div className="geo-map-overlay">Loading PostGIS coverage…</div>
            )}
            {!loading && data && data.pointsReturned === 0 && (
              <div className="geo-map-overlay">
                No verified permit coordinates match this source selection.
              </div>
            )}
          </div>
          {data?.truncated && (
            <p className="geo-map-note">
              Map output is capped at {number(data.pointsReturned)}{" "}
              {data.aggregated ? "spatial cells" : "points"} for responsiveness.
              Zoom or select a source to narrow the view.
            </p>
          )}
          {data?.aggregated && (
            <p className="geo-map-note">
              Low zoom uses PostGIS spatial cells; labeled counts represent
              records per cell and avoid transferring each permit point to the
              browser.
            </p>
          )}
          {spatialLayer === "cells" && <p className="geo-map-note">Deck cells show approximate footprints centered on returned locations. At high zoom, individual records may be represented.</p>}
          <p className="geo-map-note">
            Points are drawn at provider supplied coordinates only. This map
            does not geocode permit addresses.
          </p>
        </section>
        <aside className="geo-side-panel">
          <section>
            <div className="section-kicker">SOURCE COVERAGE COMPARISON</div>
            <h3>{data?.sources.length || 0} sources with canonical records</h3>
            <p>
              Choose a source to filter locations. Counts remain source-wide for
              comparison.
            </p>
            <div className="geo-source-list">
              {!data?.sources.length ? (
                <p className="muted">
                  No canonical permit records are stored yet.
                </p>
              ) : (
                data.sources.map((source, index) => (
                  <button
                    className={`geo-source-row ${sourceId === source.sourceId ? "selected" : ""}`}
                    key={source.sourceId}
                    onClick={() =>
                      selectSource(
                        sourceId === source.sourceId ? "" : source.sourceId,
                      )
                    }
                  >
                    <span
                      className="geo-source-marker"
                      style={{ background: palette[index % palette.length] }}
                    />
                    <span className="geo-source-main">
                      <b>{source.municipality}</b>
                      <small>{source.sourceId}</small>
                      <i>
                        <em
                          style={{
                            width: `${source.recordCount ? (100 * source.geocodedCount) / source.recordCount : 0}%`,
                            background: palette[index % palette.length],
                          }}
                        />
                      </i>
                    </span>
                    <span className="geo-source-stats">
                      <b>
                        {number(source.geocodedCount)} /{" "}
                        {number(source.recordCount)}
                      </b>
                      <small>
                        located · {number(source.missingCoordinateCount)}{" "}
                        missing
                      </small>
                    </span>
                  </button>
                ))
              )}
            </div>
          </section>
          <section className="geo-quality-panel">
            <div className="section-kicker">SPATIAL QUALITY</div>
            <div>
              <span>Partial coordinate pairs</span>
              <b>{number(summary?.partialCoordinateCount || 0)}</b>
            </div>
            <div>
              <span>Invalid coordinate pairs</span>
              <b>{number(summary?.invalidCoordinateCount || 0)}</b>
            </div>
            <div>
              <span>Spatial rule violations</span>
              <b>{number(summary?.spatialValidationFailureCount || 0)}</b>
            </div>
            <div>
              <span>Low confidence locations</span>
              <b>{number(summary?.lowConfidenceGeocodedCount || 0)}</b>
            </div>
            <div className="geo-boundary-status">
              <span>Jurisdiction boundary checks</span>
              <b>NOT CONFIGURED</b>
            </div>
            <p>
              {data?.boundaryNote ||
                "Out-of-jurisdiction status is not assessed until reviewed boundaries are configured."}
            </p>
          </section>
          <section className="geo-legend">
            <div className="section-kicker">MAP MODE</div>
            <b>{modes.find(([key]) => key === mode)?.[1]}</b>
            {mode === "record-density" ? (
              <small>Clusters show grouped point counts at low zoom.</small>
            ) : mode === "confidence" ? (
              <small>
                <i className="legend-gradient" /> Lower → higher confidence
              </small>
            ) : mode === "validation-failures" ? (
              <small>Color reflects stored finding count per record.</small>
            ) : mode === "coordinate-quality" ? (
              <small>
                Only range-validated point coordinates are mapped. Missing and
                invalid pairs appear in the metrics above.
              </small>
            ) : mode === "category" ? (
              <small>
                Color reflects the stored canonical permit category where
                available.
              </small>
            ) : (
              <small>Color identifies the source dataset for each point.</small>
            )}
          </section>
        </aside>
      </div>
      <p className="geo-attribution-note">
        MapLibre GL JS · Category colors use stored canonical values; records
        without reviewed category mappings remain unclassified. Basemap
        attribution appears on the map. The default OpenStreetMap raster service
        is a best-effort development basemap; configure a production tile
        provider with its required attribution for deployed use.
      </p>
    </div>
  );
}
