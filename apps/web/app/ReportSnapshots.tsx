"use client";

import { useEffect, useState } from "react";

type Snapshot = {
  snapshotId: string;
  generatedAt: string;
  methodologyVersion: string;
  period: { start: string; end: string; source: string | null };
  reports: string[];
  formats: string[];
};

const labels: Record<string, string> = {
  "municipality-reliability": "Municipality reliability",
  "weekly-source-health": "Weekly source health",
  "data-quality-assessment": "Data quality assessment",
  "field-completeness": "Field completeness",
  "schema-evolution": "Schema evolution",
  "confidence-distribution": "Confidence distribution",
  "duplicate-resolution": "Duplicate resolution",
  "ingestion-performance": "Ingestion performance",
};

export default function ReportSnapshots() {
  const [items, setItems] = useState<Snapshot[]>([]);
  const [selected, setSelected] = useState("");
  const [report, setReport] = useState("municipality-reliability");
  const [format, setFormat] = useState("pdf");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    fetch("/api/operations/reports/snapshots")
      .then(async (response) => {
        if (!response.ok) throw new Error("Report snapshots unavailable");
        const data = await response.json() as { items: Snapshot[] };
        setItems(data.items);
        setSelected(data.items[0]?.snapshotId || "");
      })
      .catch(() => setError("Report snapshots unavailable"))
      .finally(() => setLoading(false));
  }, []);
  const snapshot = items.find((item) => item.snapshotId === selected);
  return (
    <section className="report-panel">
      <div className="section-kicker">HISTORICAL REPORTS</div>
      <h3>Snapshot downloads</h3>
      {loading ? <p>Loading snapshots…</p> : error ? <p role="alert">{error}</p> : !snapshot ? (
        <p className="muted">No report snapshots have been published. Create one with the report snapshot command.</p>
      ) : (
        <>
          <p className="muted">Period {snapshot.period.start.slice(0, 10)} to {snapshot.period.end.slice(0, 10)} (exclusive) · {snapshot.methodologyVersion}</p>
          <div className="report-tools">
            <label>Snapshot <select value={selected} onChange={(e) => setSelected(e.target.value)}>
              {items.map((item) => <option key={item.snapshotId} value={item.snapshotId}>{item.generatedAt} · {item.snapshotId.slice(0, 8)}</option>)}
            </select></label>
            <label>Report <select value={report} onChange={(e) => setReport(e.target.value)}>
              {snapshot.reports.map((name) => <option key={name} value={name}>{labels[name] || name}</option>)}
            </select></label>
            <label>Format <select value={format} onChange={(e) => setFormat(e.target.value)}>
              {snapshot.formats.map((name) => <option key={name} value={name}>{name.toUpperCase()}</option>)}
            </select></label>
            <a className="primary" href={`/api/operations/reports/snapshots/${selected}/${report}/${format}`} download>Download report</a>
          </div>
        </>
      )}
    </section>
  );
}
