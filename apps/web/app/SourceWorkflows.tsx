"use client";
import { useEffect, useState } from "react";
import { canonicalFields, operators, type RegistrySource, workspace } from "./workspace-data";

const steps = ["Identity", "Provider", "Records endpoint", "Metadata endpoint", "Record key", "Field mapping", "Rate limits", "Availability", "Review"];
const blank = (): RegistrySource => ({ id: "", municipality: "", provider: "Socrata", datasetId: "", endpoint: "", metadataEndpoint: "", identityField: "", enabled: true,
  requestsPerSecond: 1, mapping: { version: "1.0.0", fields: [{ source: "", target: "permit_number", operator: "trim" }] } });

export default function SourceWorkflows({ canEdit, onChange }: { canEdit: boolean; onChange: () => void }) {
  const [items, setItems] = useState<RegistrySource[]>([]);
  const [draft, setDraft] = useState<RegistrySource | null>(null);
  const [editing, setEditing] = useState(false);
  const [step, setStep] = useState(0);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [saving, setSaving] = useState(false);
  const [selected, setSelected] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    workspace<{ items: RegistrySource[] }>("sources").then(r => { if (!controller.signal.aborted) setItems(r.items); })
      .catch(e => { if (!controller.signal.aborted) setError(e.message); });
    return () => controller.abort();
  }, [revision]);
  const update = (patch: Partial<RegistrySource>) => setDraft(d => d && ({ ...d, ...patch }));
  function start(source?: RegistrySource) {
    setDraft(source ? structuredClone(source) : blank()); setEditing(!!source); setStep(0); setError(""); setNotice("");
  }
  function validate() {
    if (!draft) return false;
    if (!/^[a-z0-9][a-z0-9-]{0,127}$/.test(draft.id) || !draft.municipality.trim()) { setError("Enter a valid source ID and municipality."); setStep(0); return false; }
    if (!draft.datasetId.trim()) { setError("Enter a dataset ID."); setStep(1); return false; }
    for (const [index, value] of [[2, draft.endpoint], [3, draft.metadataEndpoint]] as const) {
      try { const u = new URL(value); if (!["https:", "http:"].includes(u.protocol) || u.username || u.password) throw new Error(); }
      catch { setError("Enter a valid HTTP or HTTPS URL without credentials."); setStep(index); return false; }
    }
    if (!draft.identityField.trim()) { setError("Enter the source record key."); setStep(4); return false; }
    if ((!editing && !draft.mapping) || (draft.mapping && (!draft.mapping.version.trim() || !draft.mapping.fields.length ||
      draft.mapping.fields.some(f => !f.source.trim()) || new Set(draft.mapping.fields.map(f => f.target)).size !== draft.mapping.fields.length))) {
      setError("Provide a version and unique mapped fields with source names."); setStep(5); return false;
    }
    if (draft.requestsPerSecond != null && (draft.requestsPerSecond < 0 || draft.requestsPerSecond > 100 || (draft.requestsPerSecond > 0 && draft.requestsPerSecond < .01))) {
      setError("Rate must be zero or between 0.01 and 100."); setStep(6); return false;
    }
    return true;
  }
  async function save() {
    if (!draft || !validate()) return;
    setSaving(true); setError("");
    try {
      const { id, ...patch } = draft;
      await workspace(editing ? "sources/" + id : "sources", editing ? "PATCH" : "POST", editing ? patch : draft);
      setNotice(editing ? "Source updated." : "Source registered."); setDraft(null); setRevision(n => n + 1); onChange();
    } catch (e) { setError((e as Error).message); } finally { setSaving(false); }
  }
  async function toggle() {
    const item = items.find(s => s.id === selected);
    if (!item) return;
    setSaving(true); setError(""); setNotice("");
    try { await workspace("sources/" + item.id, "PATCH", { enabled: !item.enabled });
      setNotice(item.enabled ? "Source disabled." : "Source enabled."); setRevision(n => n + 1); onChange();
    } catch (e) { setError((e as Error).message); } finally { setSaving(false); }
  }
  function mapField(index: number, patch: Partial<NonNullable<RegistrySource["mapping"]>["fields"][number]>) {
    if (!draft?.mapping) return;
    update({ mapping: { ...draft.mapping, fields: draft.mapping.fields.map((f, i) => i === index ? { ...f, ...patch } : f) } });
  }
  return <section className="workflow-panel" aria-label="Source management">
    <div className="workflow-head"><div><div className="section-kicker">SOURCE MANAGEMENT</div><h2>Onboard and manage sources</h2></div>
      {canEdit && <button className="primary" onClick={() => start()}>Add source</button>}</div>
    {error && <p role="alert" className="alert error">{error}</p>}{notice && <p role="status" className="alert success">{notice}</p>}
    {!draft ? canEdit && <div className="workflow-controls">
      <label>Managed source<select value={selected} onChange={e => setSelected(e.target.value)}><option value="">Select a source</option>
        {items.map(s => <option key={s.id} value={s.id}>{s.municipality} · {s.id} {s.enabled ? "" : "(disabled)"}</option>)}</select></label>
      <button className="secondary" disabled={!selected} onClick={() => start(items.find(s => s.id === selected))}>Edit source</button>
      <button className="secondary" disabled={!selected || saving} onClick={toggle}>{items.find(s => s.id === selected)?.enabled ? "Disable source" : "Enable source"}</button>
    </div> : <div className="wizard">
      <ol className="wizard-steps">{steps.map((name, i) => <li key={name} aria-current={i === step ? "step" : undefined}><button className={i === step ? "on" : ""} onClick={() => { setStep(i); setError(""); }}>{i + 1}. {name}</button></li>)}</ol>
      <h3>{step + 1}. {steps[step]}</h3>
      {step === 0 && <><label>Source ID<input value={draft.id} disabled={editing} onChange={e => update({ id: e.target.value })} /></label>
        <label>Municipality<input value={draft.municipality} onChange={e => update({ municipality: e.target.value })} /></label></>}
      {step === 1 && <><label>Provider<select value={draft.provider} onChange={e => update({ provider: e.target.value })}>
        {["Socrata", "ArcGIS REST", "CARTO", "CKAN"].map(p => <option key={p}>{p}</option>)}</select></label>
        <label>Dataset ID<input value={draft.datasetId} onChange={e => update({ datasetId: e.target.value })} /></label></>}
      {step === 2 && <label>Records URL<input type="url" value={draft.endpoint} onChange={e => update({ endpoint: e.target.value })} /></label>}
      {step === 3 && <label>Metadata URL<input type="url" value={draft.metadataEndpoint} onChange={e => update({ metadataEndpoint: e.target.value })} /></label>}
      {step === 4 && <><label>Record identity field<input value={draft.identityField} onChange={e => update({ identityField: e.target.value })} /></label>
        {draft.provider === "CKAN" && <><label>CSV fallback URL<input value={draft.csvResourceUrl || ""} onChange={e => update({ csvResourceUrl: e.target.value })} /></label>
        <label>CSV identity field<input value={draft.csvIdentityField || ""} onChange={e => update({ csvIdentityField: e.target.value })} /></label></>}</>}
      {step === 5 && <>{!draft.mapping && <><p>Existing source uses its registered mapping.</p><button className="secondary" onClick={() => update({ mapping: blank().mapping })}>Set custom mapping</button></>}
        {draft.mapping && <><label>Mapping version<input value={draft.mapping.version} onChange={e => update({ mapping: { ...draft.mapping!, version: e.target.value } })} /></label>
        {draft.mapping.fields.map((f, i) => <div className="mapping-row" key={i}>
          <label>Source field<input value={f.source} onChange={e => mapField(i, { source: e.target.value })} /></label>
          <label>Canonical field<select value={f.target} onChange={e => mapField(i, { target: e.target.value })}>{canonicalFields.map(k => <option key={k}>{k}</option>)}</select></label>
          <label>Transformation<select value={f.operator} onChange={e => mapField(i, { operator: e.target.value })}>{operators.map(k => <option key={k}>{k}</option>)}</select></label>
          <button className="secondary" onClick={() => update({ mapping: { ...draft.mapping!, fields: draft.mapping!.fields.filter((_, j) => i !== j) } })}>Remove</button>
        </div>)}
        <button className="secondary" onClick={() => update({ mapping: { ...draft.mapping!, fields: [...draft.mapping!.fields, { source: "", target: canonicalFields.find(k => !draft.mapping!.fields.some(f => f.target === k)) || "permit_number", operator: "copy" }] } })}>Add field</button></>}</>}
      {step === 6 && <label>Requests per second<input type="number" min="0" max="100" step=".01" value={draft.requestsPerSecond ?? 0} onChange={e => update({ requestsPerSecond: Number(e.target.value) })} /></label>}
      {step === 7 && <label><input type="checkbox" checked={draft.enabled} onChange={e => update({ enabled: e.target.checked })} /> Enable source for synchronization</label>}
      {step === 8 && <dl className="review-list">{Object.entries(draft).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{typeof v === "object" ? JSON.stringify(v) : String(v)}</dd></div>)}</dl>}
      <div className="workflow-controls"><button className="secondary" onClick={() => setDraft(null)}>Cancel</button>
        <button className="secondary" disabled={!step} onClick={() => { setStep(step - 1); setError(""); }}>Back</button>
        {step < 8 ? <button className="primary" onClick={() => { setStep(step + 1); setError(""); }}>Next</button> :
          <button className="primary" disabled={saving} onClick={save}>{saving ? "Saving…" : "Save source"}</button>}</div>
    </div>}
  </section>;
}
