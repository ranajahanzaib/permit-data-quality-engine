"use client";
import { useEffect, useMemo, useRef, useState } from "react";
import { hierarchy, tree, select, zoom, zoomIdentity } from "d3";

type Mapping = { sourceField: string; transformationId: string; mappingVersion: string };
type GraphNode = { name: string; description: string; children?: GraphNode[] };
export default function LineageGraph({ source, run, mappings }: {
  source: string; run: string; mappings: Record<string, Mapping>;
}) {
  const svg = useRef<SVGSVGElement>(null);
  const [selected, setSelected] = useState<GraphNode | null>(null);
  const graph = useMemo(() => {
    const root: GraphNode = { name: source, description: "Source capture", children: [
      { name: "Processing run", description: run, children: Object.entries(mappings).map(([field, m]) => ({
        name: m.sourceField, description: "Source field", children: [{ name: m.transformationId, description: "Transformation · " + m.mappingVersion,
          children: [{ name: field, description: "Canonical field" }] }],
      })) },
    ] };
    const h = tree<GraphNode>().nodeSize([34, 180])(hierarchy(root));
    const nodes = h.descendants();
    const min = Math.min(...nodes.map(n => n.x)), max = Math.max(...nodes.map(n => n.x));
    return { nodes, links: h.links(), min, max };
  }, [source, run, mappings]);
  useEffect(() => {
    if (!svg.current) return;
    const el = select(svg.current);
    const behavior = zoom<SVGSVGElement, unknown>().scaleExtent([.25, 4]).on("zoom", event => {
      el.select("g.graph-viewport").attr("transform", event.transform.toString());
    });
    el.call(behavior).on("dblclick.zoom", null);
    const fit = () => {
      const width = svg.current?.getBoundingClientRect().width || 600;
      const depth = Math.max(1, ...graph.nodes.map(n => n.y));
      const scale = Math.min(1, Math.max(.25, (width - 100) / depth));
      el.call(behavior.transform, zoomIdentity.translate(16, 24 - graph.min * scale).scale(scale));
    };
    const observer = new ResizeObserver(fit);
    observer.observe(svg.current);
    fit();
    return () => { observer.disconnect(); el.on(".zoom", null); };
  }, [graph]);
  return <section className="workflow-panel"><div className="section-kicker">FIELD PROVENANCE</div><h2>Directed lineage graph</h2>
    <p>Drag to pan, scroll to zoom, or select a node for details.</p>
    <svg ref={svg} className="lineage-graph" role="group" aria-label="Directed field lineage">
      <defs><marker id="lineage-arrow" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0L10 5L0 10Z" fill="#7a9e9a" /></marker></defs>
      <g className="graph-viewport">
        {graph.links.map((l, i) => <path key={i} d={"M" + (l.source.y + 8) + "," + l.source.x + " C" + (l.source.y + 80) + "," + l.source.x + " " + (l.target.y - 80) + "," + l.target.x + " " + (l.target.y - 9) + "," + l.target.x}
          fill="none" stroke="#7a9e9a" markerEnd="url(#lineage-arrow)" />)}
        {graph.nodes.map((n, i) => <g key={i} transform={"translate(" + n.y + "," + n.x + ")"} tabIndex={0} role="button"
          aria-label={n.data.name + ": " + n.data.description} onClick={() => setSelected(n.data)}
          onKeyDown={e => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); setSelected(n.data); } }}>
          <circle r={7} fill={selected === n.data ? "#e8b86a" : "#46c7a5"} /><text x={12} dy=".35em" fill="currentColor">{n.data.name}</text></g>)}
      </g>
    </svg>
    {selected && <p role="status">{selected.name} · {selected.description}</p>}
  </section>;
}
