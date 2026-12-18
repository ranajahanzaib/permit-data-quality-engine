"use client";
import { useEffect, useState } from "react";
import { type RunStage, workspace } from "./workspace-data";

export default function PipelineWorkflow({ runId, onClose }: { runId: string; onClose: () => void }) {
  const [stages, setStages] = useState<RunStage[]>([]);
  const [logs, setLogs] = useState<RunStage[]>([]);
  const [selected, setSelected] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [filter, setFilter] = useState("all");
  useEffect(() => {
    let live = true; setLoading(true); setError(""); setSelected(null);
    Promise.all([workspace<{items: RunStage[]}>("runs/" + runId + "/stages"), workspace<{items: RunStage[]}>("runs/" + runId + "/logs")])
      .then(([s, l]) => { if (live) { setStages(s.items); setLogs(l.items); } })
      .catch(e => { if (live) setError(e.message); }).finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [runId]);
  const starts = stages.map(s => Date.parse(s.startedAt)).filter(Number.isFinite);
  const ends = stages.map(s => Date.parse(s.finishedAt || s.startedAt)).filter(Number.isFinite);
  const start = Math.min(...starts), end = Math.max(...ends), span = Math.max(1, end - start);
  return <section className="workflow-panel" aria-label="Run inspector">
    <div className="workflow-head"><div><div className="section-kicker">RUN INSPECTOR</div><h2>Execution details</h2><code>{runId}</code></div>
      <button className="secondary" onClick={onClose}>Close inspector</button></div>
    {error && <p role="alert" className="alert error">{error}</p>}
    {loading ? <p>Loading execution…</p> : !stages.length ? <p>No stage observations were stored for this run.</p> : <>
      <h3>Stage execution graph</h3>
      <div className="stage-graph">{stages.map((s, i) => <div className="stage-node-wrap" key={i}>
        <button className={selected === i ? "stage-node selected" : "stage-node"} onClick={() => setSelected(i)} aria-pressed={selected === i}>
          <b>{s.stage.replaceAll("_", " ")}</b><small>{s.status} · {s.records} records</small></button>
        {i < stages.length - 1 && <span aria-hidden="true">→</span>}</div>)}</div>
      {selected !== null && stages[selected] && <div className="workflow-detail"><h4>{stages[selected].stage}</h4>
        <p>Processed {stages[selected].processed} · quarantined {stages[selected].quarantined} · {stages[selected].durationMs ?? "—"} ms</p>
        <p>{stages[selected].errorClass || "No recorded error class"}</p></div>}
      <h3>Gantt timeline</h3>
      <div className="gantt">{stages.map((s, i) => <button key={i} className="gantt-row" onClick={() => setSelected(i)}>
        <span>{s.stage}</span><span className="gantt-track"><i style={{ marginLeft: Math.max(0, (Date.parse(s.startedAt) - start) / span * 100) + "%",
          width: Math.max(1, (Date.parse(s.finishedAt || s.startedAt) - Date.parse(s.startedAt)) / span * 100) + "%" }} /></span>
        <small>{s.durationMs ?? "—"} ms</small></button>)}</div>
      <div className="workflow-head"><h3>Structured logs</h3><label>Stage filter<select value={filter} onChange={e => setFilter(e.target.value)}>
        <option value="all">All stages</option>{[...new Set(logs.map(l => l.stage))].map(s => <option key={s}>{s}</option>)}</select></label></div>
      <div className="log-list">{logs.filter(l => filter === "all" || l.stage === filter).map((l, i) => <details key={i}>
        <summary>{l.at ? new Date(l.at).toLocaleString() : ""} · {l.stage} · {l.status}</summary><pre>{JSON.stringify(l, null, 2)}</pre></details>)}</div>
    </>}
  </section>;
}
