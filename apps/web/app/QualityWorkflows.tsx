"use client";
import { useEffect, useMemo, useState } from "react";
import { type Completeness, type Finding, type Trend, previewRequest, workspace } from "./workspace-data";

const rules = ["identity.source_missing", "identity.permit_number_missing", "date.format", "date.issue_before_application",
  "date.completion_before_issuance", "finance.negative_valuation", "finance.currency_unknown", "geo.latitude_range",
  "geo.longitude_range", "geo.coordinate_pair", "taxonomy.unclassified"];
const dimensions = ["provenance", "completeness", "validation", "freshness"];
const defaults: Record<string, number> = { provenance: 30, completeness: 25, validation: 30, freshness: 15 };
const sample = JSON.stringify({ permit_number: "P-100", application_date: "2026-01-10", issuance_date: "2026-01-12",
  permit_category: "New construction", original_address: "100 Main Street" }, null, 2);
type Preview = { violations: Array<{ rule_id: string; severity: string; explanation: string }>; confidence: { score: number; provenance: number; completeness: number; validation: number } };

export default function QualityWorkflows({ confidence = false }: { confidence?: boolean }) {
  const [source, setSource] = useState("");
  const [fields, setFields] = useState<Completeness[]>([]);
  const [trends, setTrends] = useState<Trend[]>([]);
  const [findings, setFindings] = useState<Finding[]>([]);
  const [selected, setSelected] = useState("");
  const [error, setError] = useState("");
  const [days, setDays] = useState("30");
  const [metric, setMetric] = useState<"runs" | "failed" | "recordsQuarantined">("runs");
  const [raw, setRaw] = useState(sample);
  const [overrides, setOverrides] = useState<Record<string, string>>({});
  const [weights, setWeights] = useState(defaults);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [running, setRunning] = useState(false);
  const [previewError, setPreviewError] = useState("");
  useEffect(() => {
    let live = true; setError("");
    const filter = source ? "&source=" + encodeURIComponent(source) : "";
    Promise.all([
      workspace<{items: Completeness[]}>("quality/completeness?limit=500&latest=true" + filter),
      workspace<{items: Trend[]}>("quality/trends?days=" + days + filter),
      workspace<{items: Finding[]}>("quality/violations?limit=200" + filter),
    ]).then(([c, t, f]) => { if (live) { setFields(c.items); setTrends(t.items); setFindings(f.items); } })
      .catch(e => { if (live) setError(e.message); });
    return () => { live = false; };
  }, [source, days]);
  const sources = [...new Set([...fields.map(f => f.sourceId), ...findings.map(f => f.sourceId)])].sort();
  const latest = useMemo(() => {
    const cells = new Map<string, Completeness>();
    for (const f of fields) { const key = f.sourceId + ":" + f.field; if (!cells.has(key)) cells.set(key, f); }
    return [...cells.values()];
  }, [fields]);
  const pareto = useMemo(() => {
    const counts = new Map<string, number>();
    for (const f of findings) counts.set(f.violation.rule_id, (counts.get(f.violation.rule_id) || 0) + 1);
    return [...counts].sort((a, b) => b[1] - a[1]);
  }, [findings]);
  async function runPreview() {
    setRunning(true); setPreviewError(""); setPreview(null);
    try {
      const record = JSON.parse(raw);
      if (!record || Array.isArray(record) || typeof record !== "object") throw new Error("Enter a JSON object.");
      const total = Object.values(weights).reduce((a, b) => a + b, 0);
      if (!total || !((weights.provenance + weights.completeness + weights.validation) > 0)) throw new Error("At least one observed weight must be positive.");
      const normalized = Object.fromEntries(Object.entries(weights).map(([k, v]) => [k, v / total]));
      const policy = Object.entries(overrides).filter(([, v]) => v !== "default").map(([rule_id, v]) => ({
        rule_id, enabled: v !== "off", severity: ["info", "warning", "error", "critical"].includes(v) ? v : null,
      }));
      setPreview(await workspace<Preview>("quality/preview", "POST", previewRequest(record, policy, normalized)));
    } catch (e) { setPreviewError((e as Error).message); } finally { setRunning(false); }
  }
  const maximum = Math.max(1, ...trends.map(t => t[metric]));
  const maxFindings = Math.max(1, ...pareto.map(([, n]) => n));
  let cumulative = 0;
  return <div className="quality-workflows">
    <section className="workflow-panel"><div className="workflow-head"><div><div className="section-kicker">QUALITY OBSERVATIONS</div><h2>Completeness heatmap and trends</h2></div>
      <div className="workflow-controls"><label>Source<select value={source} onChange={e => { setSource(e.target.value); setSelected(""); }}><option value="">All sources</option>{sources.map(s => <option key={s}>{s}</option>)}</select></label>
      <label>Period<select value={days} onChange={e => { setDays(e.target.value); setSelected(""); }}><option value="7">7 days</option><option value="30">30 days</option><option value="90">90 days</option></select></label></div></div>
      {error && <p role="alert">{error}</p>}
      {latest.length ? <div className="heatmap">{latest.map(f => <button key={f.sourceId + f.field} className={selected === f.sourceId + ":" + f.field ? "selected" : ""}
        style={{ backgroundColor: "rgba(42, 160, 130, " + (0.12 + (f.ratio || 0) * .65) + ")" }}
        onClick={() => setSelected(f.sourceId + ":" + f.field)}><small>{f.sourceId}</small><b>{f.field}</b><span>{f.ratio == null ? "—" : (f.ratio * 100).toFixed(1) + "%"}</span></button>)}</div> : <p>No stored completeness observations.</p>}
      {selected && latest.filter(f => f.sourceId + ":" + f.field === selected).map(f => <p role="status" key={selected}>{f.populated} of {f.total} populated · {new Date(f.observedAt).toLocaleString()}</p>)}
      <div className="workflow-head"><h3>Run trend</h3><label>Trend metric<select value={metric} onChange={e => setMetric(e.target.value as typeof metric)}>
        <option value="runs">Runs</option><option value="failed">Failed runs</option><option value="recordsQuarantined">Quarantined records</option></select></label></div>
      {trends.length ? <div className="trend-bars">{trends.map(t => <button key={t.day} title={t.day + ": " + t.runs + " runs"} onClick={() => setSelected(t.day)}>
        <i style={{ height: (t[metric] / maximum * 100) + "%" }} /><small>{t.day.slice(5)}</small></button>)}</div> : <p>No runs in this period.</p>}
      {trends.filter(t => t.day === selected).map(t => <p role="status" key={t.day}>{t.day} · {t.succeeded} succeeded, {t.partial} partial, {t.failed} failed · {t.recordsQuarantined} quarantined</p>)}
      <h3>Violation Pareto</h3><p>Latest {findings.length} stored findings, limited to 200.</p>
      <div className="pareto">{pareto.map(([rule, count]) => { cumulative += count; return <button key={rule} onClick={() => setSelected(rule)}>
        <span>{rule}</span><i style={{ width: (count / maxFindings * 100) + "%" }} /><small>{count} · {(cumulative / findings.length * 100).toFixed(0)}% cumulative</small></button>; })}</div>
      {pareto.some(([r]) => r === selected) && <div role="status">{findings.filter(f => f.violation.rule_id === selected).map((f, i) => <p key={i}>{f.permitNumber || f.sourceRecordId} · {f.violation.explanation}</p>)}</div>}
    </section>
    <section className="workflow-panel"><div className="section-kicker">ISOLATED PREVIEW</div><h2>{confidence ? "Confidence weight preview" : "Rule tester"}</h2>
      <p>Evaluate a sample using the quality engine. Preview results are never published.</p>
      <label>Canonical sample JSON<textarea rows={8} value={raw} onChange={e => setRaw(e.target.value)} /></label>
      <details open={!confidence}><summary>Validation rule overrides</summary><div className="workflow-controls">{rules.map(rule => <label key={rule}>{rule}
        <select value={overrides[rule] || "default"} onChange={e => setOverrides(p => ({ ...p, [rule]: e.target.value }))}>
          {["default", "off", "info", "warning", "error", "critical"].map(s => <option key={s}>{s}</option>)}</select></label>)}</div></details>
      <details open={confidence}><summary>Confidence weights</summary><div className="workflow-controls">{dimensions.map(d => <label key={d}>{d} · {weights[d]}
        <input type="range" min="0" max="100" value={weights[d]} onChange={e => setWeights(p => ({ ...p, [d]: Number(e.target.value) }))} /></label>)}</div>
        <p>Weights are normalized to 100% on preview. Freshness remains unscored without a verified timestamp.</p>
        <button className="secondary" onClick={() => setWeights(defaults)}>Reset weights</button></details>
      <button className="primary" disabled={running} onClick={runPreview}>{running ? "Evaluating…" : "Run preview"}</button>
      {previewError && <p role="alert">{previewError}</p>}
      {preview && <div className="workflow-detail" role="status"><h3>Preview score {preview.confidence.score} / 100</h3>
        <p>Provenance {preview.confidence.provenance} · completeness {preview.confidence.completeness} · validation {preview.confidence.validation}</p>
        {preview.violations.length ? preview.violations.map((v, i) => <p key={i}>{v.rule_id} · {v.severity} · {v.explanation}</p>) : <p>No findings.</p>}</div>}
    </section>
  </div>;
}
