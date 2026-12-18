"use client";
import { useEffect, useRef, useState } from "react";
import type { Map as MapLibreMap } from "maplibre-gl";
import type { MapboxOverlay } from "@deck.gl/mapbox";

type Point = { longitude: number; latitude: number; sourceId: string; confidence: number | null; violationCount: number; aggregateCount?: number; category: string | null; status?: string | null };
export default function SpatialLayers({ map, ready, points, layer, zoom, mode }: {
  map: MapLibreMap | null; ready: boolean; points: Point[]; layer: "map" | "points" | "cells"; zoom: number; mode: string;
}) {
  const [overlayReady, setOverlayReady] = useState(false);
  const overlay = useRef<MapboxOverlay | null>(null);
  useEffect(() => {
    if (!map || !ready) return;
    let disposed = false;
    import("@deck.gl/mapbox").then(({ MapboxOverlay }) => {
      if (disposed) return;
      const control = new MapboxOverlay({ interleaved: false, layers: [] });
      overlay.current = control;
      map.addControl(control as unknown as Parameters<MapLibreMap["addControl"]>[0]);
      setOverlayReady(true);
    }).catch(() => {});
    return () => { disposed = true; if (overlay.current) {
      map.removeControl(overlay.current as unknown as Parameters<MapLibreMap["removeControl"]>[0]); overlay.current = null;
    } };
  }, [map, ready]);
  useEffect(() => {
    if (!map || !ready || !overlayReady) return;
    let disposed = false;
    const ids = ["permitSignalClusters", "permitSignalClusterCount", "permitSignalPointsLayer"];
    ids.forEach(id => { if (map.getLayer(id)) map.setLayoutProperty(id, "visibility", layer === "map" ? "visible" : "none"); });
    if (layer === "map") { overlay.current?.setProps({ layers: [] }); return; }
    import("@deck.gl/layers").then(({ ScatterplotLayer, PolygonLayer }) => {
      if (disposed || !overlay.current) return;
      const color = (p: Point): [number, number, number, number] => {
        if (mode === "confidence") return p.confidence == null ? [130, 140, 150, 200] : [Math.round(220 - p.confidence * 1.7), Math.round(95 + p.confidence), 110, 210];
        if (mode === "validation-failures") return p.violationCount ? [225, 105, 105, 220] : [55, 185, 155, 205];
        if (mode === "source-coverage" || mode === "category") {
          const key = mode === "source-coverage" ? p.sourceId : p.category || "Unclassified";
          const palette: Array<[number, number, number, number]> = [[70,199,165,210],[129,184,235,210],[233,185,109,210],[226,126,139,210],[167,143,224,210],[120,200,208,210]];
          const hash = Array.from(key).reduce((n, c) => (n * 31 + c.charCodeAt(0)) >>> 0, 0);
          return palette[hash % palette.length];
        }
        return [55, 185, 155, 205];
      };
      const step = zoom <= 4 ? 1 : zoom <= 6 ? .25 : zoom <= 8 ? .05 : .01;
      const layers = layer === "cells" ? [new PolygonLayer<Point>({
        id: "permit-cells", data: points, pickable: true, getFillColor: color, getLineColor: [160, 230, 210, 220], stroked: true,
        getPolygon: p => { const x = p.longitude, y = p.latitude, d = step / 2; return [[x-d,y-d],[x+d,y-d],[x+d,y+d],[x-d,y+d]]; },
        updateTriggers: { getPolygon: [step], getFillColor: [mode] },
      })] : [new ScatterplotLayer<Point>({ id: "permit-points", data: points, pickable: true, getPosition: p => [p.longitude, p.latitude],
        getFillColor: color, getRadius: p => Math.min(28, 5 + Math.sqrt(p.aggregateCount || 1)), radiusUnits: "pixels",
        updateTriggers: { getFillColor: [mode] } })];
      overlay.current.setProps({ layers, getTooltip: ({ object }: { object?: Point }) => object ? object.sourceId + " · " + (object.aggregateCount || 1) + " records" : null });
    }).catch(() => {});
    return () => { disposed = true; };
  }, [map, ready, overlayReady, points, layer, zoom, mode]);
  return null;
}
