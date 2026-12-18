"use client";
import { useEffect, useState } from "react";
import { canonicalFields, type PermitDetail, type PermitVersion, workspace } from "./workspace-data";

export type PermitView = { name: string; query: string; columns: string[] };
export const permitColumns = ["sourceId", "municipalityId", "permitNumber", "confidence", "violationCount", "lastSeenAt"];
export function PermitControls({ user, query, setQuery, columns, setColumns }: {
  user: string; query: string; setQuery: (s: string) => void; columns: string[]; setColumns: (s: string[]) => void;
}) {
  const [views, setViews] = useState<PermitView[]>([]);
  const [name, setName] = useState("");
  const [status, setStatus] = useState("");
  const [exporting, setExporting] = useState(false);
  const key = "permitsignal:permit-views:" + user;
  useEffect(() => { try { setViews(JSON.parse(localStorage.getItem(key) || "[]")); } catch { setViews([]); } }, [key]);
  function persist(next: PermitView[]) { setViews(next); localStorage.setItem(key, JSON.stringify(next)); }
  async function exportParquet() {
    setExporting(true); setStatus("");
    try {
      const items: Record<string, unknown>[] = []; let cursor = "";
      do {
        const params = new URLSearchParams({ limit: "200" });
        if (query.trim()) params.set("q", query.trim()); if (cursor) params.set("cursor", cursor);
        const r = await fetch("/api/operations/permits?" + params, { cache: "no-store" });
        const data = await r.json(); if (!r.ok) throw new Error(data.error || "Export failed");
        items.push(...data.items); const next = data.nextCursor || "";
        if (next && next === cursor) throw new Error("Invalid pagination cursor"); cursor = next;
      } while (cursor);
      const { parquetWriteBuffer } = await import("hyparquet-writer");
      const columnData = columns.map(name => ({ name, type: name === "confidence" ? "DOUBLE" as const : name === "violationCount" ? "INT32" as const : "STRING" as const,
        data: items.map(row => row[name] == null ? null : name === "confidence" || name === "violationCount" ? Number(row[name]) : String(row[name])) }));
      const bytes = parquetWriteBuffer({ columnData });
      const url = URL.createObjectURL(new Blob([bytes], { type: "application/vnd.apache.parquet" }));
      const a = document.createElement("a"); a.href = url; a.download = "permit-summaries.parquet"; a.click(); URL.revokeObjectURL(url);
      setStatus("Exported " + items.length + " matching records.");
    } catch (e) { setStatus((e as Error).message); } finally { setExporting(false); }
  }
  return <section className="workflow-panel"><div className="workflow-head"><div><div className="section-kicker">EXPLORER SETTINGS</div><h2>Views and columns</h2></div>
    <button className="secondary" disabled={exporting} onClick={exportParquet}>{exporting ? "Exporting…" : "Export Parquet"}</button></div>
    <div className="workflow-controls"><label>Saved view<select defaultValue="" onChange={e => {
      const v = views.find(x => x.name === e.target.value); if (v) { setQuery(v.query); setColumns(v.columns); setName(v.name); } }}>
      <option value="">Choose a view</option>{views.map(v => <option key={v.name}>{v.name}</option>)}</select></label>
      <label>View name<input value={name} onChange={e => setName(e.target.value)} /></label>
      <button className="secondary" disabled={!name.trim()} onClick={() => { persist([...views.filter(v => v.name !== name.trim()), { name: name.trim(), query, columns }]); setStatus("View saved in this browser."); }}>Save view</button>
      <button className="secondary" disabled={!views.some(v => v.name === name)} onClick={() => { persist(views.filter(v => v.name !== name)); setName(""); setStatus("View removed."); }}>Delete view</button></div>
    <fieldset className="column-options"><legend>Visible columns</legend>{permitColumns.map(c => <label key={c}><input type="checkbox" checked={columns.includes(c)}
      disabled={columns.length === 1 && columns.includes(c)} onChange={() => setColumns(columns.includes(c) ? columns.filter(x => x !== c) : permitColumns.filter(x => x === c || columns.includes(x)))} /> {c}</label>)}</fieldset>
    {status && <p role="status">{status}</p>}
  </section>;
}

export function PermitDiff({ sourceId, recordId, onClose }: { sourceId: string; recordId: string; onClose: () => void }) {
  const [detail, setDetail] = useState<PermitDetail | null>(null);
  const [versions, setVersions] = useState<PermitVersion[]>([]);
  const [left, setLeft] = useState("current"), [right, setRight] = useState("current");
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true; setError(""); setDetail(null);
    const path = "permits/" + encodeURIComponent(sourceId) + "/" + encodeURIComponent(recordId);
    Promise.all([workspace<PermitDetail>(path), workspace<{items: PermitVersion[]}>(path + "/versions")])
      .then(([d, v]) => { if (live) { setDetail(d); setVersions(v.items); setRight("current"); setLeft(v.items[0] ? String(v.items[0].id) : "current"); } })
      .catch(e => { if (live) setError(e.message); });
    return () => { live = false; };
  }, [sourceId, recordId]);
  const fields = (id: string) => id === "current" ? detail?.record.fields || {} : versions.find(v => String(v.id) === id)?.fields || {};
  const a = fields(left), b = fields(right);
  return <section className="workflow-panel" aria-label="Field comparison"><div className="workflow-head"><div><div className="section-kicker">RECORD HISTORY</div><h2>Split-pane field diff</h2></div>
    <button className="secondary" onClick={onClose}>Close comparison</button></div>
    {error && <p role="alert">{error}</p>}{!detail && !error ? <p>Loading versions…</p> : detail && <>
      <div className="diff-panes">{[0, 1].map(i => {
        const current = i ? b : a, comparison = i ? a : b;
        return <div key={i}><label>{i ? "Right version" : "Left version"}<select value={i ? right : left} onChange={e => (i ? setRight : setLeft)(e.target.value)}>
          <option value="current">Current record</option>{versions.map(v => <option key={v.id} value={v.id}>{new Date(v.observedAt).toLocaleString()}</option>)}</select></label>
          {canonicalFields.filter(k => k in current || k in comparison).map(k => <div className={JSON.stringify(current[k]) !== JSON.stringify(comparison[k]) ? "diff-changed" : ""} key={k}>
            <b>{k}</b><span>{current[k] == null ? "—" : String(current[k])}</span></div>)}</div>;
      })}</div>
    </>}
  </section>;
}
