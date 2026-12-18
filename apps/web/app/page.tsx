"use client";
import dynamic from "next/dynamic";
import ReportSnapshots from "./ReportSnapshots";
import SourceWorkflows from "./SourceWorkflows";
import PipelineWorkflow from "./PipelineWorkflow";
import { PermitControls, PermitDiff, permitColumns } from "./PermitWorkflows";
import QualityWorkflows from "./QualityWorkflows";
import LineageGraph from "./LineageGraph";
import { type RegistrySource, workspace } from "./workspace-data";
import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";

type Source = {
  checkAvailable?: boolean;
  enabled?: boolean;
  id: string;
  municipality: string;
  region: string;
  country: string;
  title: string;
  provider: string;
  datasetId: string;
  datasetUrl: string;
  endpoint: string;
  metadataEndpoint: string;
  license: string;
  coverage: string;
  historicalCoverage: string;
  frequency: string;
  identityField: string;
  incrementalField: string;
  notes: string;
};
type Observation = {
  sourceId: string;
  provider: string;
  status: "reachable" | "unavailable";
  observedAt: string;
  latencyMs: number;
  rows?: number;
  fields?: string[];
  fieldCount?: number;
  providerUpdatedAt?: string | null;
  capabilities?: string[];
  error?: string;
};
type Operational = {
  sourceCount: number;
  canonicalRecordCount: number;
  runCount: number;
  succeededRunCount: number;
  partialRunCount: number;
  failedRunCount: number;
  averageConfidence: number | null;
  latestRunAt: string | null;
  observedAt: string;
};
type RunItem = {
  id: string;
  sourceId: string;
  state: string;
  mode: string;
  replayOfRunId: string | null;
  startedAt: string;
  finishedAt: string | null;
  pagesFetched: number;
  recordsFetched: number;
  recordsProcessed: number;
  recordsQuarantined: number;
};
type PermitItem = {
  sourceId: string;
  sourceRecordId: string;
  municipalityId: string;
  permitNumber: string | null;
  confidence: number | null;
  violationCount: number;
  lastSeenAt: string;
};
type ResultPage<T> = { items: T[]; nextCursor?: string };
type QualitySummary = {
  violationsBySeverity: Record<string, number>;
  observedAt: string;
};
type JobSummary = {
  id: number;
  sourceId: string;
  state: "queued" | "running" | "succeeded" | "failed" | "cancelled";
  attempts: number;
  requestedAt: string;
  cancelRequestedAt: string | null;
  errorMessage: string | null;
  options?: Record<string, unknown>;
};
type Incident = {
  id: number;
  sourceId: string | null;
  municipality: string | null;
  kind: string;
  severity: string;
  status: "open" | "acknowledged" | "resolved";
  title: string;
  details: Record<string, unknown>;
  openedAt: string;
  updatedAt: string;
  assignedTo: string | null;
  resolvedAt: string | null;
};
type SourceSchedule = {
  sourceId: string;
  configured: boolean;
  enabled: boolean;
  intervalSeconds: number;
  maxPages: number;
  pageSize: number;
  nextRunAt: string;
  lastJobId: number | null;
  updatedAt: string | null;
};
type AuthUser = {
  username: string;
  role:
    | "administrator"
    | "data_engineer"
    | "quality_reviewer"
    | "read_only_analyst";
  expiresAt: string;
};
type DuplicateReview = {
  id: number;
  status: string;
  score: number;
  algorithmVersion: string;
  evidence: Record<string, boolean>;
  notes: string;
  reviewedBy: string | null;
  reviewedAt: string | null;
  firstObservedAt: string;
  lastObservedAt: string;
  leftSourceId: string;
  leftRecordId: string;
  leftMunicipalityId: string;
  leftPermitNumber: string | null;
  leftCategory: string | null;
  leftIssuanceDate: string | null;
  rightSourceId: string;
  rightRecordId: string;
  rightMunicipalityId: string;
  rightPermitNumber: string | null;
  rightCategory: string | null;
  rightIssuanceDate: string | null;
};
type LineageData = {
  record: {
    sourceId: string;
    sourceRecordId: string;
    municipalityId: string;
    permitNumber: string | null;
    contentFingerprint: string;
    mappingVersion: string;
    contractVersion: string;
    lastSeenAt: string;
    fieldLineage: Record<
      string,
      { sourceField: string; transformationId: string; mappingVersion: string }
    >;
    violations: Array<{
      ruleId: string;
      ruleVersion: string;
      severity: string;
      field: string | null;
      expected: string;
      explanation: string;
      resolutionStatus: string;
    }>;
    confidence: {
      score: number;
      provenance: number;
      completeness: number;
      validation: number;
      freshness: number | null;
      methodologyVersion: string;
    };
  };
  rawArtifact: {
    id: number;
    runId: string;
    sourceId: string;
    objectKey: string;
    sha256: string;
    byteLength: number;
    pageNumber: number;
    createdAt: string;
  } | null;
  processingRun: {
    id: string;
    sourceId: string;
    mode: string;
    state: string;
    startedAt: string;
    finishedAt: string | null;
    replayOfRunId: string | null;
  };
  sourceRun: {
    id: string;
    sourceId: string;
    mode: string;
    state: string;
    startedAt: string;
    finishedAt: string | null;
    replayOfRunId: string | null;
  } | null;
};
type QualityReport = {
  report: string;
  generatedAt: string;
  scope: string;
  totals: {
    recordCount: number;
    scoredRecordCount: number;
    unscoredRecordCount: number;
    averageConfidence: number | null;
  };
  sources: Array<{
    sourceId: string;
    municipalityId: string;
    recordCount: number;
    scoredRecordCount: number;
    unscoredRecordCount: number;
    lowConfidenceCount: number;
    averageConfidence: number | null;
    lastSeenAt: string | null;
  }>;
  violationsBySeverity: Record<string, number>;
  runsByState: Record<string, number>;
};
type StoredSchema = {
  id: number;
  sourceId: string;
  municipality: string;
  provider: string;
  runId: string | null;
  observedAt: string;
  sha256: string;
  fields: Array<{ name: string; type?: string; nullable?: boolean | null }>;
  fieldDetailAvailable: boolean;
};
type SchemaDiff = {
  latest: StoredSchema;
  previous: StoredSchema | null;
  changes: Array<{
    name: string;
    kind: string;
    before?: { name: string; type?: string; nullable?: boolean | null };
    after?: { name: string; type?: string; nullable?: boolean | null };
  }>;
  risk: string;
  comparisonAvailable: boolean;
};
const GeographicCoverage = dynamic(() => import("./GeographicCoverage"), {
  ssr: false,
  loading: () => <div className="empty">Preparing the interactive map…</div>,
});
const nav = [
  { label: "Overview", icon: "◉", group: "OPERATIONS" },
  { label: "Data sources", icon: "◈", group: "OPERATIONS" },
  { label: "Schema registry", icon: "⌁", group: "OPERATIONS" },
  { label: "Pipeline runs", icon: "⇢", group: "OPERATIONS" },
  { label: "Permit explorer", icon: "▤", group: "QUALITY" },
  { label: "Data quality", icon: "⊞", group: "QUALITY" },
  { label: "Confidence analysis", icon: "◌", group: "QUALITY" },
  { label: "Duplicate review", icon: "⇄", group: "QUALITY" },
  { label: "Data lineage", icon: "⤳", group: "GOVERNANCE" },
  { label: "Geographic coverage", icon: "◎", group: "GOVERNANCE" },
  { label: "Incidents", icon: "△", group: "GOVERNANCE" },
  { label: "Reports", icon: "▧", group: "GOVERNANCE" },
  { label: "Configuration", icon: "⚙", group: "SYSTEM" },
  { label: "Reliability Lab", icon: "⚗", group: "SYSTEM" },
];
const dateRanges = ["24 hours", "7 days", "30 days", "All time"] as const;
const fmt = (n?: number) =>
  n == null || !Number.isFinite(n)
    ? "—"
    : new Intl.NumberFormat("en-US").format(n);
const date = (s?: string) =>
  s
    ? new Intl.DateTimeFormat(undefined, {
        dateStyle: "medium",
        timeStyle: "short",
      }).format(new Date(s))
    : "Not checked";
const dateInRange = (value: string, range: (typeof dateRanges)[number]) => {
  if (range === "All time") return true;
  const age = Date.now() - new Date(value).getTime();
  const limit = range === "24 hours" ? 24 * 60 * 60_000 : range === "7 days" ? 7 * 24 * 60 * 60_000 : 30 * 24 * 60 * 60_000;
  return Number.isFinite(age) && age >= 0 && age <= limit;
};
export default function Home() {
  const [auth, setAuth] = useState<AuthUser | null>(null);
  const [authChecked, setAuthChecked] = useState(false);
  const [authError, setAuthError] = useState("");
  const [sources, setSources] = useState<Source[]>([]);
  const [checks, setChecks] = useState<Record<string, Observation>>({});
  const [busy, setBusy] = useState<string[]>([]);
  const [tab, setTab] = useState("Overview");
  const [dateRange, setDateRange] = useState<(typeof dateRanges)[number]>("All time");
  const [environment, setEnvironment] = useState<"connected" | "sandbox">("connected");
  const [theme, setTheme] = useState<"dark" | "light">("dark");
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [paletteQuery, setPaletteQuery] = useState("");
  const [globalSearch, setGlobalSearch] = useState("");
  const [globalPermits, setGlobalPermits] = useState<PermitItem[]>([]);
  const [searchOpen, setSearchOpen] = useState(false);
  const [notificationsOpen, setNotificationsOpen] = useState(false);
  const [toolbarOpen, setToolbarOpen] = useState(false);
  const [notifications, setNotifications] = useState<Incident[]>([]);
  const [urlReady, setUrlReady] = useState(false);
  const globalSearchRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [provider, setProvider] = useState("All providers");
  const [view, setView] = useState<"table" | "cards">("table");
  const [selected, setSelected] = useState<Source | null>(null);
  const [error, setError] = useState("");
  const [operational, setOperational] = useState<Operational | null>(null);
  const [operationalUnavailable, setOperationalUnavailable] = useState(false);
  const [runs, setRuns] = useState<ResultPage<RunItem> | null>(null);
  const [permits, setPermits] = useState<ResultPage<PermitItem> | null>(null);
  const [workspaceError, setWorkspaceError] = useState("");
  const [lineageSelection, setLineageSelection] = useState<{
    sourceId: string;
    recordId: string;
  } | null>(null);
  const [lineage, setLineage] = useState<LineageData | null>(null);
  const [lineageLoading, setLineageLoading] = useState(false);
  const [lineageError, setLineageError] = useState("");
  const [runsRefresh, setRunsRefresh] = useState(0);
  const [quality, setQuality] = useState<QualitySummary | null>(null);
  const [replayingRun, setReplayingRun] = useState<string | null>(null);
  const [permitSearch, setPermitSearch] = useState("");
  const [columns, setColumns] = useState(permitColumns);
  const [diffPermit, setDiffPermit] = useState<{sourceId: string; recordId: string} | null>(null);
  const [inspectedRun, setInspectedRun] = useState<string | null>(null);
  const [sourceRevision, setSourceRevision] = useState(0);
  const [sourceJobs, setSourceJobs] = useState<Record<string, JobSummary>>({});
  const [syncing, setSyncing] = useState<string[]>([]);
  const [sourceSchedules, setSourceSchedules] = useState<
    Record<string, SourceSchedule>
  >({});
  const [scheduleInterval, setScheduleInterval] = useState("1440");
  const [scheduleMaxPages, setScheduleMaxPages] = useState("1");
  const [schedulePageSize, setSchedulePageSize] = useState("100");
  const [scheduleSaving, setScheduleSaving] = useState(false);
  const [scheduleError, setScheduleError] = useState("");
  const [syncMode, setSyncMode] = useState<
    "snapshot" | "full_refresh" | "backfill"
  >("snapshot");
  const [syncMaxPages, setSyncMaxPages] = useState("1");
  const [syncPageSize, setSyncPageSize] = useState("100");
  const [backfillCursor, setBackfillCursor] = useState("");
  const [backfillKey, setBackfillKey] = useState("");
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const requestedTab = params.get("tab");
    const validTabs = ["Overview", ...nav.map((item) => item.label)];
    if (requestedTab && validTabs.includes(requestedTab)) setTab(requestedTab);
    const range = params.get("range");
    if (dateRanges.includes(range as (typeof dateRanges)[number])) setDateRange(range as (typeof dateRanges)[number]);
    setQuery(params.get("sourceQuery") || "");
    setProvider(params.get("provider") || "All providers");
    setPermitSearch(params.get("permitQuery") || "");
    try {
      const preferences = JSON.parse(localStorage.getItem("permitsignal:preferences") || "{}");
      if (preferences.theme === "light" || preferences.theme === "dark") setTheme(preferences.theme);
      if (preferences.environment === "connected" || preferences.environment === "sandbox") setEnvironment(preferences.environment);
      if (!params.has("range") && dateRanges.includes(preferences.dateRange)) setDateRange(preferences.dateRange);
    } catch { /* Ignore invalid local preferences. */ }
    setUrlReady(true);
  }, []);
  useEffect(() => {
    if (!urlReady) return;
    const params = new URLSearchParams(window.location.search);
    const values: Record<string, string> = { tab, range: dateRange, sourceQuery: query, provider, permitQuery: permitSearch };
    for (const [key, value] of Object.entries(values)) {
      if (!value || (key === "provider" && value === "All providers") || (key === "tab" && value === "Overview")) params.delete(key);
      else params.set(key, value);
    }
    const search = params.toString();
    window.history.replaceState(null, "", `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`);
  }, [tab, dateRange, query, provider, permitSearch, urlReady]);
  useEffect(() => {
    const restoreView = () => {
      const params = new URLSearchParams(window.location.search);
      const requestedTab = params.get("tab");
      if (requestedTab && ["Overview", ...nav.map((item) => item.label)].includes(requestedTab)) setTab(requestedTab);
      else setTab("Overview");
      const range = params.get("range");
      if (dateRanges.includes(range as (typeof dateRanges)[number])) setDateRange(range as (typeof dateRanges)[number]);
      setQuery(params.get("sourceQuery") || "");
      setProvider(params.get("provider") || "All providers");
      setPermitSearch(params.get("permitQuery") || "");
    };
    window.addEventListener("popstate", restoreView);
    return () => window.removeEventListener("popstate", restoreView);
  }, []);
  useEffect(() => {
    if (!urlReady) return;
    localStorage.setItem("permitsignal:preferences", JSON.stringify({ theme, environment, dateRange }));
    document.documentElement.dataset.theme = theme;
  }, [theme, environment, dateRange, urlReady]);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setPaletteOpen((open) => !open);
        setPaletteQuery("");
      }
      if (event.key === "Escape") {
        setPaletteOpen(false);
        setSearchOpen(false);
        setNotificationsOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
  useEffect(() => {
    if (!auth) return;
    fetch("/api/operations/incidents?status=open&limit=8")
      .then(async (response) => response.ok ? response.json() : { items: [] })
      .then((body) => setNotifications(Array.isArray(body.items) ? body.items : []))
      .catch(() => setNotifications([]));
  }, [auth?.username]);
  useEffect(() => {
    const term = globalSearch.trim();
    if (!auth || term.length < 2) { setGlobalPermits([]); return; }
    const controller = new AbortController();
    const timeout = window.setTimeout(() => {
      fetch(`/api/operations/permits?limit=5&q=${encodeURIComponent(term)}`, { signal: controller.signal })
        .then(async (response) => response.ok ? response.json() : { items: [] })
        .then((body) => setGlobalPermits(Array.isArray(body.items) ? body.items : []))
        .catch(() => { if (!controller.signal.aborted) setGlobalPermits([]); });
    }, 220);
    return () => { window.clearTimeout(timeout); controller.abort(); };
  }, [auth?.username, globalSearch]);
  useEffect(() => {
    fetch("/api/auth/me")
      .then(async (response) => {
        if (!response.ok) throw new Error("Sign in required");
        return response.json();
      })
      .then((user: AuthUser) => setAuth(user))
      .catch(() => setAuth(null))
      .finally(() => setAuthChecked(true));
  }, []);
  useEffect(() => {
    if (!auth) return;
    fetch("/api/sources")
      .then(async (r) => {
        if (!r.ok) throw new Error("Source registry could not be loaded.");
        return r.json();
      })
      .then(async (r) => {
        try {
          const registry = await workspace<{items: RegistrySource[]}>("sources");
          const original = new Map<string, Source>(r.sources.map((s: Source) => [s.id, s]));
          setSources(registry.items.map(s => ({ ...original.get(s.id), ...s,
            checkAvailable: !!original.get(s.id) && original.get(s.id)?.endpoint === s.endpoint && original.get(s.id)?.metadataEndpoint === s.metadataEndpoint,
            title: original.get(s.id)?.title || s.datasetId, region: original.get(s.id)?.region || "",
            country: original.get(s.id)?.country || "", datasetUrl: original.get(s.id)?.datasetUrl || s.endpoint,
            license: original.get(s.id)?.license || "Not recorded", coverage: original.get(s.id)?.coverage || s.municipality,
            historicalCoverage: original.get(s.id)?.historicalCoverage || "Not recorded",
            frequency: original.get(s.id)?.frequency || "Not recorded", incrementalField: original.get(s.id)?.incrementalField || "",
            notes: original.get(s.id)?.notes || "" })));
        } catch { setSources(r.sources); }
      })
      .catch((e) => setError(e.message));
    fetch("/api/operations/overview")
      .then(async (r) => {
        if (!r.ok) throw new Error("Operational API unavailable");
        return r.json();
      })
      .then(setOperational)
      .catch(() => setOperationalUnavailable(true));
    try {
      setChecks(
        JSON.parse(localStorage.getItem("permitsignal:checks") || "{}"),
      );
    } catch {
      setChecks({});
    }
  }, [auth?.username, sourceRevision]);
  useEffect(() => {
    if (!auth) return;
    if (tab === "Data quality")
      fetch("/api/operations/quality")
        .then(async (r) => {
          if (!r.ok) throw new Error();
          return r.json();
        })
        .then(setQuality)
        .catch(() =>
          setWorkspaceError("Stored quality summary could not be loaded."),
        );
    if (tab !== "Pipeline runs" && tab !== "Permit explorer") return;
    const endpoint =
      tab === "Pipeline runs"
        ? "/api/operations/runs?limit=50"
        : `/api/operations/permits?limit=50${permitSearch.trim() ? `&q=${encodeURIComponent(permitSearch.trim())}` : ""}`;
    fetch(endpoint)
      .then(async (r) => {
        if (!r.ok) throw new Error("Stored records could not be loaded");
        return r.json();
      })
      .then((data) => {
        if (tab === "Pipeline runs") setRuns(data);
        else setPermits(data);
        setWorkspaceError("");
      })
      .catch((e) => setWorkspaceError(e.message));
  }, [tab, permitSearch, runsRefresh, auth?.username]);
  useEffect(() => {
    if (!auth || !selected || selected.id === "about") return;
    setScheduleError("");
    fetch(`/api/operations/sources/${encodeURIComponent(selected.id)}/schedule`)
      .then(async (r) => {
        const data = await r.json();
        if (!r.ok)
          throw new Error(data.error || "Schedule could not be loaded");
        return data as SourceSchedule;
      })
      .then((schedule) => {
        setSourceSchedules((previous) => ({
          ...previous,
          [selected.id]: schedule,
        }));
        setScheduleInterval(
          String(Math.max(1, Math.round(schedule.intervalSeconds / 60))),
        );
        setScheduleMaxPages(String(schedule.maxPages));
        setSchedulePageSize(String(schedule.pageSize));
      })
      .catch((e) =>
        setScheduleError(
          e instanceof Error ? e.message : "Schedule could not be loaded",
        ),
      );
  }, [auth?.username, selected?.id]);
  useEffect(() => {
    if (!auth || tab !== "Data lineage" || !lineageSelection) return;
    setLineageLoading(true);
    setLineageError("");
    fetch(
      `/api/operations/lineage/${encodeURIComponent(lineageSelection.sourceId)}/${encodeURIComponent(lineageSelection.recordId)}`,
    )
      .then(async (r) => {
        const d = await r.json();
        if (!r.ok)
          throw new Error(d.error || "Record lineage could not be loaded");
        return d as LineageData;
      })
      .then(setLineage)
      .catch((e) => {
        setLineage(null);
        setLineageError(
          e instanceof Error ? e.message : "Record lineage could not be loaded",
        );
      })
      .finally(() => setLineageLoading(false));
  }, [
    auth?.username,
    tab,
    lineageSelection?.sourceId,
    lineageSelection?.recordId,
  ]);
  const activeJobKeys = Object.entries(sourceJobs)
    .filter(([, job]) => job.state === "queued" || job.state === "running")
    .map(([sourceId, job]) => `${sourceId}:${job.id}`)
    .join(",");
  useEffect(() => {
    if (!auth) return;
    const activeJobs = Object.entries(sourceJobs).filter(
      ([, job]) => job.state === "queued" || job.state === "running",
    );
    if (!activeJobs.length) return;
    const refresh = () =>
      activeJobs.forEach(([sourceId, job]) =>
        fetch(`/api/operations/jobs/${job.id}`)
          .then(async (r) => {
            if (!r.ok) throw new Error();
            return r.json();
          })
          .then((next) =>
            setSourceJobs((previous) => ({ ...previous, [sourceId]: next })),
          )
          .catch(() => {}),
      );
    const timer = setInterval(refresh, 2000);
    return () => clearInterval(timer);
  }, [activeJobKeys, auth?.username]);
  async function signIn(username: string, password: string) {
    setAuthError("");
    const response = await fetch("/api/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ username, password }),
    });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || "Sign in failed");
    setAuth(result as AuthUser);
  }
  async function signOut() {
    await fetch("/api/auth/logout", { method: "POST" });
    setAuth(null);
    setSources([]);
    setRuns(null);
    setPermits(null);
    setOperational(null);
    setQuality(null);
    setSelected(null);
  }
  async function loadNext(kind: "runs" | "permits") {
    const current = kind === "runs" ? runs : permits;
    if (!current?.nextCursor) return;
    const endpoint =
      kind === "runs" ? "/api/operations/runs" : "/api/operations/permits";
    try {
      const params = new URLSearchParams({
        limit: "50",
        cursor: current.nextCursor,
      });
      if (kind === "permits" && permitSearch.trim())
        params.set("q", permitSearch.trim());
      const response = await fetch(`${endpoint}?${params}`);
      if (!response.ok) throw new Error();
      const next = await response.json();
      if (kind === "runs")
        setRuns({
          items: [...(runs?.items || []), ...next.items],
          nextCursor: next.nextCursor,
        });
      else
        setPermits({
          items: [...(permits?.items || []), ...next.items],
          nextCursor: next.nextCursor,
        });
    } catch {
      setWorkspaceError("The next page could not be loaded.");
    }
  }
  async function queueSync(source: Source) {
    setSyncing((previous) => [...previous, source.id]);
    setError("");
    try {
      const options = {
        mode: syncMode,
        maxPages: Number(syncMaxPages),
        pageSize: Number(syncPageSize),
        ...(syncMode === "backfill"
          ? {
              startCursor: backfillCursor,
              ...(backfillKey ? { backfillKey } : {}),
            }
          : {}),
      };
      const response = await fetch(
        `/api/operations/sources/${encodeURIComponent(source.id)}/sync`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(options),
        },
      );
      const job = await response.json();
      if (!response.ok)
        throw new Error(job.error || "Synchronization could not be queued");
      setSourceJobs((previous) => ({ ...previous, [source.id]: job }));
      if (typeof job.options?.backfillKey === "string")
        setBackfillKey(job.options.backfillKey);
    } catch (e) {
      setError(
        e instanceof Error ? e.message : "Synchronization could not be queued",
      );
    } finally {
      setSyncing((previous) => previous.filter((id) => id !== source.id));
    }
  }
  async function cancelSync(job: JobSummary) {
    try {
      const response = await fetch(`/api/operations/jobs/${job.id}/cancel`, {
        method: "POST",
      });
      const next = await response.json();
      if (!response.ok) throw new Error(next.error || `Job is ${next.state}`);
      setSourceJobs((previous) => ({ ...previous, [job.sourceId]: next }));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Job could not be cancelled");
    }
  }
  async function retrySync(job: JobSummary) {
    try {
      const response = await fetch(`/api/operations/jobs/${job.id}/retry`, {
        method: "POST",
      });
      const next = await response.json();
      if (!response.ok)
        throw new Error(next.error || "Job could not be retried");
      setSourceJobs((previous) => ({ ...previous, [job.sourceId]: next }));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Job could not be retried");
    }
  }
  async function replayRun(run: RunItem) {
    setReplayingRun(run.id);
    setWorkspaceError("");
    try {
      const response = await fetch(
        `/api/operations/runs/${encodeURIComponent(run.id)}/replay`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ maxPages: 100 }),
        },
      );
      const job = await response.json();
      if (!response.ok)
        throw new Error(job.error || "Replay could not be queued");
      setSourceJobs((previous) => ({ ...previous, [run.sourceId]: job }));
      setRunsRefresh((value) => value + 1);
    } catch (e) {
      setWorkspaceError(
        e instanceof Error ? e.message : "Replay could not be queued",
      );
    } finally {
      setReplayingRun(null);
    }
  }
  async function saveSchedule(source: Source, enabled: boolean) {
    setScheduleSaving(true);
    setScheduleError("");
    try {
      const response = await fetch(
        `/api/operations/sources/${encodeURIComponent(source.id)}/schedule`,
        {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            enabled,
            intervalSeconds: Number(scheduleInterval) * 60,
            maxPages: Number(scheduleMaxPages),
            pageSize: Number(schedulePageSize),
          }),
        },
      );
      const schedule = await response.json();
      if (!response.ok)
        throw new Error(schedule.error || "Schedule could not be saved");
      setSourceSchedules((previous) => ({
        ...previous,
        [source.id]: schedule,
      }));
    } catch (e) {
      setScheduleError(
        e instanceof Error ? e.message : "Schedule could not be saved",
      );
    } finally {
      setScheduleSaving(false);
    }
  }
  const saveCheck = (result: Observation) =>
    setChecks((prev) => {
      const next = { ...prev, [result.sourceId]: result };
      localStorage.setItem("permitsignal:checks", JSON.stringify(next));
      return next;
    });
  async function testSource(source: Source) {
    if (source.checkAvailable === false) return;
    setBusy((v) => [...v, source.id]);
    setError("");
    try {
      const res = await fetch(
        `/api/sources/${encodeURIComponent(source.id)}/check`,
        { method: "POST" },
      );
      const data = await res.json();
      saveCheck(data);
    } catch (e) {
      const result: Observation = {
        sourceId: source.id,
        provider: source.provider,
        status: "unavailable",
        observedAt: new Date().toISOString(),
        latencyMs: 0,
        error: e instanceof Error ? e.message : "Connection check failed",
      };
      saveCheck(result);
    } finally {
      setBusy((v) => v.filter((x) => x !== source.id));
    }
  }
  const filtered = useMemo(
    () =>
      sources.filter(
        (s) =>
          `${s.municipality} ${s.title} ${s.provider} ${s.datasetId}`
            .toLowerCase()
            .includes(query.toLowerCase()) &&
          (provider === "All providers" || provider === s.provider),
      ),
    [sources, query, provider],
  );
  const globalSourceMatches = useMemo(() => {
    const value = globalSearch.trim().toLowerCase();
    return value ? sources.filter((source) => `${source.municipality} ${source.title} ${source.provider} ${source.datasetId}`.toLowerCase().includes(value)).slice(0, 5) : [];
  }, [sources, globalSearch]);
  const globalPermitMatches = useMemo(() => {
    return globalPermits;
  }, [globalPermits]);
  const reachable = Object.values(checks).filter(
    (c) => c.status === "reachable",
  ).length;
  const rows = Object.values(checks)
    .filter((c) => c.status === "reachable")
    .reduce((n, c) => n + (c.rows || 0), 0);
  const failing = Object.values(checks).filter(
    (c) => c.status === "unavailable",
  ).length;
  const fields = Object.values(checks)
    .filter((c) => c.status === "reachable")
    .reduce((n, c) => n + (c.fieldCount || 0), 0);
  const canEngineer =
    auth?.role === "administrator" || auth?.role === "data_engineer";
  const canReview =
    auth?.role === "administrator" || auth?.role === "quality_reviewer";
  const checkAll = async () => {
    for (const s of sources.filter(s => s.checkAvailable !== false)) await testSource(s);
  };
  const exportRegistry = () => {
    const blob = new Blob(
      [
        JSON.stringify(
          {
            exportedAt: new Date().toISOString(),
            sources: sources.map((source) => ({
              ...source,
              lastObservation: checks[source.id] || null,
            })),
          },
          null,
          2,
        ),
      ],
      { type: "application/json" },
    );
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = "permitsignal-source-observations.json";
    a.click();
    URL.revokeObjectURL(a.href);
  };
  if (!authChecked)
    return (
      <main className="auth-shell">
        <div className="auth-card">
          <b>PermitSignal</b>
          <p>Checking your session…</p>
        </div>
      </main>
    );
  if (!auth)
    return (
      <LoginPanel
        error={authError}
        onLogin={async (username, password) => {
          try {
            await signIn(username, password);
          } catch (e) {
            setAuthError(e instanceof Error ? e.message : "Sign in failed");
            throw e;
          }
        }}
      />
    );
  return (
    <main className="shell">
      <aside className="sidebar">
        <a className="brand" href="#overview">
          <span className="brandmark">
            P<span>·</span>
          </span>
          <span className="brandtext">
            <b>PermitSignal</b>
            <small>DATA RELIABILITY</small>
          </span>
        </a>
        <div className="workspace">
          <span className="workspace-icon">⌘</span>
          <span>
            <small>WORKSPACE</small>
            <b>Municipal data</b>
          </span>
          <span className="chev">⌄</span>
        </div>
        {["OPERATIONS", "QUALITY", "GOVERNANCE", "SYSTEM"].map((group) => (
          <div key={group}>
            <div className="nav-label">{group}</div>
            <nav>
              {nav
                .filter((n) => n.group === group)
                .map((n) => (
                  <button
                    key={n.label}
                    className={tab === n.label ? "active" : ""}
                    aria-label={n.label}
                    aria-current={tab === n.label ? "page" : undefined}
                    onClick={() => setTab(n.label)}
                  >
                    <span className="nav-icon" aria-hidden="true">{n.icon}</span>
                    {n.label}
                  </button>
                ))}
            </nav>
          </div>
        ))}
        <div className="sidebar-bottom">
          <span className="live-dot" /> AUTHENTICATED WORKSPACE{" "}
          <span className="version">v0.3</span>
          <div className="profile">
            <span className="avatar">
              {auth.username.slice(0, 2).toUpperCase()}
            </span>
            <span>
              <b>{auth.username}</b>
              <small>{auth.role.replaceAll("_", " ")}</small>
            </span>
          </div>
        </div>
      </aside>
      <section className="content">
        <header className="topbar">
          <div className="crumb">
            Workspace <span>/</span> <b>{tab}</b>
          </div>
          <div className="top-actions">
            <div className="toolbar-menu-wrap">
              <button className="help global-toolbar-trigger" aria-expanded={toolbarOpen} onClick={() => setToolbarOpen((open) => !open)}>⌘ <span>Controls</span></button>
              {toolbarOpen && <div className="toolbar-panel">
            <label className="top-control">ENVIRONMENT
              <select aria-label="Environment context" value={environment} onChange={(event) => { const value = event.target.value as "connected" | "sandbox"; setEnvironment(value); if (value === "sandbox") setTab("Reliability Lab"); }}>
                <option value="connected">Connected workspace</option>
                <option value="sandbox">Isolated sandbox</option>
              </select>
            </label>
            <label className="top-control">DATE RANGE
              <select aria-label="Date range" value={dateRange} onChange={(event) => setDateRange(event.target.value as (typeof dateRanges)[number])}>
                {dateRanges.map((range) => <option key={range}>{range}</option>)}
              </select>
            </label>
            <div className="global-search-wrap" onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setSearchOpen(false); }}>
              <label className="global-search">⌕ <input ref={globalSearchRef} value={globalSearch} onFocus={() => setSearchOpen(true)} onChange={(event) => { setGlobalSearch(event.target.value); setSearchOpen(true); }} placeholder="Search sources and permits" aria-label="Global search" /><kbd>⌘ K</kbd></label>
              {searchOpen && globalSearch.trim() && <div className="top-popover search-results" role="listbox">
                {globalSourceMatches.map((source) => <button key={`source-${source.id}`} role="option" onClick={() => { setSelected(source); setTab("Data sources"); setSearchOpen(false); globalSearchRef.current?.blur(); }}><small>SOURCE</small><span>{source.municipality}</span><b>{source.title}</b></button>)}
                {globalPermitMatches.map((permit) => <button key={`permit-${permit.sourceId}-${permit.sourceRecordId}`} role="option" onClick={() => { setPermitSearch(permit.permitNumber || permit.municipalityId); setTab("Permit explorer"); setSearchOpen(false); globalSearchRef.current?.blur(); }}><small>PERMIT</small><span>{permit.municipalityId}</span><b>{permit.permitNumber || permit.sourceRecordId}</b></button>)}
                {!globalSourceMatches.length && !globalPermitMatches.length && <p>No matching loaded sources or permits.</p>}
              </div>}
            </div>
            <span className={`system-state ${operationalUnavailable ? "offline" : ""}`} title={operational ? `Latest database snapshot ${date(operational.observedAt)}` : "Operational API status"}><i />{operational ? "API AVAILABLE" : operationalUnavailable ? "API UNAVAILABLE" : "CHECKING"}</span>
            <button className="icon-control notification-button" aria-label={`Notifications, ${notifications.length} open`} onClick={() => setNotificationsOpen((open) => !open)}>♧{notifications.length > 0 && <i>{notifications.length}</i>}</button>
            <button className="icon-control" aria-label={`Switch to ${theme === "dark" ? "light" : "dark"} theme`} onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>{theme === "dark" ? "☼" : "☾"}</button>
            <span className={`system-state ${operationalUnavailable ? "offline" : ""}`} title={operational ? `Latest database snapshot ${date(operational.observedAt)}` : "Operational API status"}><i />{operational ? "API AVAILABLE" : operationalUnavailable ? "API UNAVAILABLE" : "CHECKING"}</span>
            {notificationsOpen && <div className="top-popover notifications-popover"><div className="popover-heading"><b>Open incidents</b><button onClick={() => setNotificationsOpen(false)}>×</button></div>{notifications.length ? notifications.slice(0, 5).map((item) => <button key={item.id} onClick={() => { setTab("Incidents"); setNotificationsOpen(false); setToolbarOpen(false); }}><small className={`severity-tag ${item.severity}`}>{item.severity}</small><span>{item.title}</span><small>{item.municipality || item.sourceId || "System"}</small></button>) : <p>No open incidents were returned.</p>}<button className="popover-link" onClick={() => { setTab("Incidents"); setNotificationsOpen(false); setToolbarOpen(false); }}>View incident workspace →</button></div>}
              </div>}
            </div>
            <span className="mode" title={`Signed in as ${auth.username}`}><i /> AUTHENTICATED · {auth.role.replaceAll("_", " ").toUpperCase()}</span>
            <button className="secondary" onClick={signOut}>
              Sign out
            </button>
            <button
              className="help"
              onClick={() =>
                setSelected({
                  id: "about",
                  municipality: "About observations",
                  region: "",
                  country: "",
                  title: "What these numbers mean",
                  provider: "",
                  datasetId: "",
                  datasetUrl: "",
                  endpoint: "",
                  metadataEndpoint: "",
                  license: "",
                  coverage: "",
                  historicalCoverage: "",
                  frequency: "",
                  identityField: "",
                  incrementalField: "",
                  notes:
                    "Provider checks issue read-only metadata and aggregate count queries. Results are time-stamped in this browser; they are not historical reliability measurements. Bounded permit ingestions and quality results are stored by the local pipeline.",
                })
              }
            >
              ⓘ <span>About</span>
            </button>
          </div>
        </header>
        <div className="page">
          <div className="page-heading">
            <div>
              <div className="eyebrow">
                PERMITSIGNAL <span>·</span> SOURCE OBSERVATORY
              </div>
              <h1>{tab === "Overview" ? "Data reliability overview" : tab}</h1>
              <p>
                Trace each provider observation back to its municipal source.
              </p>
            </div>
            <div className="heading-actions">
              <button className="secondary" onClick={exportRegistry}>
                ↓ <span>Export observations</span>
              </button>
              <button
                className="primary"
                disabled={!sources.length || busy.length > 0}
                onClick={checkAll}
              >
                ↻{" "}
                <span>
                  {busy.length ? "Checking sources…" : "Check all sources"}
                </span>
              </button>
            </div>
          </div>
          {error && (
            <div className="alert error">
              <span>!</span>
              {error}
              <button onClick={() => setError("")}>×</button>
            </div>
          )}
          <div className="banner">
            <span className="banner-icon">◉</span>
            <div>
              <b>Read-only provider observations</b>
              <p>
                Counts and fields below come from official endpoints when you
                check them. Source checks do not fetch permit rows. The local
                pipeline snapshot below comes from stored database records.
              </p>
            </div>
            <span className="banner-tag">LIVE LOCAL DATA</span>
          </div>
          {tab === "Overview" && (
            <section className="ops-snapshot">
              <div>
                <div className="section-kicker">LOCAL PIPELINE SNAPSHOT</div>
                <h2>Persisted ingestion activity</h2>
                <p>
                  {operational
                    ? `Observed ${date(operational.observedAt)} · latest run ${date(operational.latestRunAt || undefined)}`
                    : operationalUnavailable
                      ? "Operational API unavailable"
                      : "Loading database snapshot…"}
                </p>
              </div>
              <div className="ops-values">
                <div>
                  <b>{fmt(operational?.canonicalRecordCount)}</b>
                  <small>CANONICAL RECORDS</small>
                </div>
                <div>
                  <b>{fmt(operational?.runCount)}</b>
                  <small>INGESTION RUNS</small>
                </div>
                <div>
                  <b>
                    {operational
                      ? `${operational.succeededRunCount} / ${operational.partialRunCount} / ${operational.failedRunCount}`
                      : "—"}
                  </b>
                  <small>SUCCEEDED / PARTIAL / FAILED</small>
                </div>
                <div>
                  <b>
                    {operational?.averageConfidence == null
                      ? "—"
                      : `${operational.averageConfidence.toFixed(1)} / 100`}
                  </b>
                  <small>AVERAGE CONFIDENCE</small>
                </div>
              </div>
            </section>
          )}
          {tab === "Data sources" && <SourceWorkflows canEdit={canEngineer} onChange={() => setSourceRevision(n => n + 1)} />}
          {(tab === "Overview" || tab === "Data sources") && (
            <>
              <div className="metrics">
                <Metric
                  label="SOURCES REACHABLE"
                  value={`${reachable} / ${sources.length || "—"}`}
                  foot={
                    reachable
                      ? "Successful checks saved in this browser"
                      : "Run a check to measure endpoint reachability"
                  }
                  icon="↗"
                />
                <Metric
                  label="UPSTREAM ROWS"
                  value={reachable ? fmt(rows) : "—"}
                  foot="Current provider totals; not ingested records"
                  icon="▤"
                />
                <Metric
                  label="DISCOVERED FIELDS"
                  value={reachable ? fmt(fields) : "—"}
                  foot="Fields observed in reachable schemas"
                  icon="⌁"
                />
                <Metric
                  label="FAILED CHECKS"
                  value={failing ? fmt(failing) : "0"}
                  foot={
                    failing
                      ? "Latest provider checks failed"
                      : "No failures observed in this browser"
                  }
                  icon="△"
                  alert={failing > 0}
                />
              </div>
              <div className="section-head">
                <div>
                  <div className="section-kicker">
                    SOURCE REGISTRY{" "}
                    <span className="count">
                      {String(sources.length).padStart(2, "0")}
                    </span>
                  </div>
                  <h2>Municipal connectors</h2>
                  <p>{tab === "Overview" ? "Six official datasets across four provider APIs" : sources.length + " registered datasets across " + new Set(sources.map(s => s.provider)).size + " provider types"}</p>
                </div>
                <div className="section-actions">
                  <label className="search">
                    ⌕{" "}
                    <input
                      placeholder="Search municipality or dataset…"
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                    />
                  </label>
                  <select
                    className="filter"
                    aria-label="Filter by provider"
                    value={provider}
                    onChange={(e) => setProvider(e.target.value)}
                  >
                    <option>All providers</option>
                    {[...new Set(sources.map((s) => s.provider))].map((p) => (
                      <option key={p}>{p}</option>
                    ))}
                  </select>
                  <div className="view-switch">
                    <button
                      className={view === "table" ? "on" : ""}
                      onClick={() => setView("table")}
                      aria-label="Table view"
                    >
                      ☷
                    </button>
                    <button
                      className={view === "cards" ? "on" : ""}
                      onClick={() => setView("cards")}
                      aria-label="Card view"
                    >
                      ▦
                    </button>
                  </div>
                </div>
              </div>
              {view === "table" ? (
                <div className="source-table">
                  <div className="table-head">
                    <span>SOURCE / DATASET</span>
                    <span>CONNECTOR</span>
                    <span>LAST CHECK</span>
                    <span>UPSTREAM ROWS</span>
                    <span>SCHEMA</span>
                    <span>STATUS</span>
                    <span />
                  </div>
                  {filtered.map((source) => {
                    const c = checks[source.id];
                    return (
                      <div className="source-row" key={source.id}>
                        <button
                          className="source-name"
                          onClick={() => setSelected(source)}
                        >
                          <span className="city-icon">
                            {source.municipality.slice(0, 1)}
                          </span>
                          <span>
                            <b>{source.municipality}</b>
                            <small>{source.title}</small>
                          </span>
                        </button>
                        <span className="connector">
                          <b>{source.provider}</b>
                          <small>{source.datasetId}</small>
                        </span>
                        <span className="last-run">
                          {c ? date(c.observedAt) : "—"}
                          <small>
                            {c ? `${c.latencyMs} ms` : "Never checked"}
                          </small>
                        </span>
                        <span className="record-count">
                          {c?.status === "reachable" ? fmt(c.rows) : "—"}
                        </span>
                        <span className="record-count">
                          {c?.status === "reachable"
                            ? `${fmt(c.fieldCount)} fields`
                            : "—"}
                        </span>
                        <span>
                          {!c ? (
                            <em className="state idle">
                              <i /> UNCHECKED
                            </em>
                          ) : c.status === "reachable" ? (
                            <em className="state healthy">
                              <i /> REACHABLE
                            </em>
                          ) : (
                            <em className="state failed">
                              <i /> FAILED
                            </em>
                          )}
                        </span>
                        <button
                          className="check-button"
                          disabled={busy.includes(source.id) || source.checkAvailable === false}
                          title={source.checkAvailable === false ? "Live checks are available for unchanged bundled sources" : undefined}
                          onClick={() => testSource(source)}
                        >
                          {busy.includes(source.id) ? (
                            <span className="spinner" />
                          ) : (
                            "Test"
                          )}
                        </button>
                      </div>
                    );
                  })}
                  {filtered.length === 0 && (
                    <div className="empty">No sources match these filters.</div>
                  )}
                </div>
              ) : (
                <div className="source-cards">
                  {filtered.map((source) => {
                    const c = checks[source.id];
                    return (
                      <article className="source-card" key={source.id}>
                        <div className="source-card-head">
                          <span className="city-icon">
                            {source.municipality[0]}
                          </span>
                          <em
                            className={`state ${c?.status === "reachable" ? "healthy" : c?.status === "unavailable" ? "failed" : "idle"}`}
                          >
                            <i />
                            {c?.status || "unchecked"}
                          </em>
                        </div>
                        <h3>{source.municipality}</h3>
                        <p>{source.title}</p>
                        <div className="card-meta">
                          <span>{source.provider}</span>
                          <span>
                            {c?.status === "reachable"
                              ? `${fmt(c.rows)} source rows`
                              : "No observation"}
                          </span>
                        </div>
                        <div className="card-actions">
                          <button
                            className="secondary"
                            onClick={() => setSelected(source)}
                          >
                            Source details
                          </button>
                          <button
                            className="primary"
                            disabled={busy.includes(source.id) || source.checkAvailable === false}
                            title={source.checkAvailable === false ? "Live checks are available for unchanged bundled sources" : undefined}
                            onClick={() => testSource(source)}
                          >
                            {busy.includes(source.id)
                              ? "Checking…"
                              : "Test source"}
                          </button>
                        </div>
                      </article>
                    );
                  })}
                </div>
              )}
              <div className="lower-grid">
                <article className="panel">
                  <div className="panel-heading">
                    <div>
                      <div className="section-kicker">
                        CONNECTOR CAPABILITIES
                      </div>
                      <h2>Provider adapters</h2>
                    </div>
                    <span className="subtle-pill">4 TYPES</span>
                  </div>
                  <div className="provider-grid">
                    {[
                      "Socrata · SoQL metadata and count",
                      "ArcGIS REST · layer schema and count",
                      "CARTO · fixed read-only SQL",
                      "CKAN · package and DataStore discovery",
                    ].map((x, i) => (
                      <div className="provider-item" key={x}>
                        <span className="provider-number">0{i + 1}</span>
                        <span>{x}</span>
                        <i>●</i>
                      </div>
                    ))}
                  </div>
                </article>
                <article className="panel">
                  <div className="panel-heading">
                    <div>
                      <div className="section-kicker">OBSERVATION WINDOW</div>
                      <h2>Latest provider responses</h2>
                    </div>
                    <span className="subtle-pill">BROWSER LOCAL</span>
                  </div>
                  <div className="observation-list">
                    {sources.slice(0, 4).map((s) => {
                      const c = checks[s.id];
                      return (
                        <div className="observation" key={s.id}>
                          <span className={`obs-dot ${c?.status || "idle"}`} />
                          <span>
                            <b>
                              {s.municipality} · {s.provider}
                            </b>
                            <small>
                              {c ? date(c.observedAt) : "No check recorded"}
                            </small>
                          </span>
                          <strong>
                            {c?.status === "reachable"
                              ? `${c.latencyMs}ms`
                              : c?.status === "unavailable"
                                ? "Failed"
                                : "—"}
                          </strong>
                        </div>
                      );
                    })}
                  </div>
                </article>
              </div>
            </>
          )}
          {tab === "Schema registry" && (
            <SchemaView
              sources={sources}
              checks={checks}
              onInspect={setSelected}
            />
          )}
          {tab === "Pipeline runs" && inspectedRun && <PipelineWorkflow runId={inspectedRun} onClose={() => setInspectedRun(null)} />}
          {tab === "Pipeline runs" && (
            <section className="operational-table">
              <div className="panel-heading">
                <div>
                  <div className="section-kicker">STORED LOCAL DATA</div>
                  <h2>Ingestion run history</h2>
                  <p>
                    Stored run metadata, bounded to 50 rows per page. Replay
                    processes retained pages with the current quality contract.
                  </p>
                </div>
                <span className="subtle-pill">
                  {runs ? `${runs.items.length} ROWS` : "LOADING"}
                </span>
              </div>
              {workspaceError ? (
                <div className="empty">{workspaceError}</div>
              ) : !runs ? (
                <div className="empty">Loading stored data…</div>
              ) : runs.items.length === 0 ? (
                <div className="empty">No stored rows.</div>
              ) : (
                <div className="operational-scroll">
                  <table>
                    <thead>
                      <tr>
                        {[
                          "SOURCE",
                          "STATE",
                          "MODE",
                          "STARTED",
                          "PAGES",
                          "FETCHED",
                          "PROCESSED",
                          "QUARANTINED",
                          "ACTION",
                        ].map((h) => (
                          <th key={h}>{h}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                  {runs.items.filter((run) => dateInRange(run.startedAt, dateRange)).map((run) => (
                        <tr key={run.id}>
                          <td><button className="text-button" onClick={() => setInspectedRun(run.id)}>{run.sourceId} · Inspect</button></td>
                          <td>{run.state}</td>
                          <td>
                            {run.replayOfRunId
                              ? `raw replay of ${run.replayOfRunId.slice(0, 8)}`
                              : run.mode}
                          </td>
                          <td>{date(run.startedAt)}</td>
                          <td>{fmt(run.pagesFetched)}</td>
                          <td>{fmt(run.recordsFetched)}</td>
                          <td>{fmt(run.recordsProcessed)}</td>
                          <td>{fmt(run.recordsQuarantined)}</td>
                          <td>
                            <button
                              className="text-button"
                              disabled={
                                !canEngineer ||
                                replayingRun === run.id ||
                                !!run.replayOfRunId ||
                                run.mode === "raw_replay" ||
                                run.pagesFetched === 0
                              }
                              title={
                                run.replayOfRunId
                                  ? "Replay the original source run instead"
                                  : run.pagesFetched === 0
                                    ? "This run has no retained pages"
                                    : "Replay retained raw pages"
                              }
                              onClick={() => replayRun(run)}
                            >
                              {replayingRun === run.id ? "Queueing…" : "Replay"}
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {!!runs?.nextCursor && (
                <div className="table-more">
                  <button
                    className="secondary"
                    onClick={() => loadNext("runs")}
                  >
                    Load next page →
                  </button>
                </div>
              )}
            </section>
          )}
          {tab === "Permit explorer" && (
            <>
              <PermitControls user={auth?.username || ""} query={permitSearch} setQuery={setPermitSearch} columns={columns} setColumns={setColumns} />
              {diffPermit && <PermitDiff {...diffPermit} onClose={() => setDiffPermit(null)} />}
              <div className="permit-toolbar">
                <label className="permit-search">
                  ⌕{" "}
                  <input
                    placeholder="Search permit number, municipality, or source…"
                    value={permitSearch}
                    onChange={(e) => setPermitSearch(e.target.value)}
                  />
                </label>
                <a
                  className="secondary permit-export"
                  href={`/api/operations/permits/export${permitSearch.trim() ? `?q=${encodeURIComponent(permitSearch.trim())}` : ""}`}
                  download
                >
                  ↓ Export matching CSV
                </a>
              </div>
              <p className="permit-export-note">
                Exports every stored match using the current search. The file
                contains privacy-limited canonical summaries, not raw municipal
                records.
              </p>
              <OperationalTable
                title="Canonical permit summaries"
                description="Privacy-limited view; raw source records and personal contact fields are not returned."
                error={workspaceError}
                headers={columns.map(c => ({sourceId:"SOURCE", municipalityId:"MUNICIPALITY", permitNumber:"PERMIT NUMBER", confidence:"CONFIDENCE", violationCount:"VIOLATIONS", lastSeenAt:"LAST SEEN"}[c] || c))}
                rows={(permits?.items || []).filter(x => dateInRange(x.lastSeenAt, dateRange)).map(x => columns.map(c => {
                  const value = x[c as keyof PermitItem];
                  return c === "lastSeenAt" ? date(x.lastSeenAt) : c === "confidence" ? x.confidence == null ? "—" : x.confidence.toFixed(1) + " / 100" : value == null ? "—" : String(value);
                }))}
                loading={!permits && !workspaceError}
                more={!!permits?.nextCursor}
                onMore={() => loadNext("permits")}
                extraActionLabel="Compare"
                onExtraAction={(index) => { const x = permits?.items.filter(p => dateInRange(p.lastSeenAt, dateRange))[index]; if (x) setDiffPermit({ sourceId: x.sourceId, recordId: x.sourceRecordId }); }}
                actionLabel="Trace"
                onAction={(index) => {
                  const item = permits?.items.filter(p => dateInRange(p.lastSeenAt, dateRange))[index];
                  if (item) {
                    setLineageSelection({
                      sourceId: item.sourceId,
                      recordId: item.sourceRecordId,
                    });
                    setTab("Data lineage");
                  }
                }}
              />
            </>
          )}
          {tab === "Data quality" && <QualityWorkflows />}
          {tab === "Data quality" && (
            <section className="quality-summary">
              <div className="panel-heading">
                <div>
                  <div className="section-kicker">
                    STORED VALIDATION RESULTS
                  </div>
                  <h2>Violation summary</h2>
                  <p>
                    {quality
                      ? `Observed ${date(quality.observedAt)} · counts include persisted canonical records.`
                      : "Loading quality summary…"}
                  </p>
                </div>
                <span className="subtle-pill">DATABASE</span>
              </div>
              {workspaceError ? (
                <div className="empty">{workspaceError}</div>
              ) : (
                <div className="quality-levels">
                  {Object.entries(quality?.violationsBySeverity || {}).map(
                    ([severity, count]) => (
                      <div key={severity}>
                        <span className={`quality-severity ${severity}`}>
                          {severity.toUpperCase()}
                        </span>
                        <b>{fmt(count)}</b>
                        <small>STORED VIOLATIONS</small>
                      </div>
                    ),
                  )}
                  {quality &&
                    Object.keys(quality.violationsBySeverity).length === 0 && (
                      <div className="empty">No stored violations.</div>
                    )}
                </div>
              )}
            </section>
          )}
          {tab === "Confidence analysis" && <QualityWorkflows confidence />}
          {tab === "Confidence analysis" && (
            <section className="quality-summary">
              <div className="panel-heading">
                <div>
                  <div className="section-kicker">
                    STORED CONFIDENCE RESULTS
                  </div>
                  <h2>Canonical record confidence</h2>
                  <p>
                    Aggregate across currently stored records; historical trend
                    snapshots are not implemented.
                  </p>
                </div>
                <span className="subtle-pill">METHODOLOGY V1</span>
              </div>
              <div className="confidence-aggregate">
                <b>
                  {operational?.averageConfidence == null
                    ? "—"
                    : `${operational.averageConfidence.toFixed(1)} / 100`}
                </b>
                <span>
                  {fmt(operational?.canonicalRecordCount)} scored canonical
                  records · latest database snapshot{" "}
                  {date(operational?.observedAt)}
                </span>
              </div>
            </section>
          )}
          {tab === "Duplicate review" && (
            <DuplicateReviewView
              canEngineer={canEngineer}
              canReview={canReview}
            />
          )}
          {tab === "Data lineage" && (
            <LineageView
              data={lineage}
              selection={lineageSelection}
              loading={lineageLoading}
              error={lineageError}
              onBrowse={() => setTab("Permit explorer")}
            />
          )}
          {tab === "Geographic coverage" && <GeographicCoverage />}
          {tab === "Incidents" && <IncidentView canReview={canReview} />}
          {tab === "Reports" && <ReportsView />}
          {tab === "Configuration" && <ConfigurationWorkspace
            dateRange={dateRange}
            setDateRange={setDateRange}
            environment={environment}
            setEnvironment={(value) => { setEnvironment(value); if (value === "sandbox") setTab("Reliability Lab"); }}
            theme={theme}
            setTheme={setTheme}
          />}
          {tab === "Reliability Lab" && <ReliabilityLab />}
          <footer className="footer-note">
            <span>⛨</span> Source metadata is attributable <i /> Counts are
            provider-reported <i /> Observations stored in this browser{" "}
            <a
              href="https://data.cityofchicago.org/Buildings/Building-Permits/ydr8-5enu"
              target="_blank"
              rel="noreferrer"
            >
              Chicago source ↗
            </a>
          </footer>
        </div>
      </section>
      {paletteOpen && <div className="palette-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget) setPaletteOpen(false); }}>
        <section className="command-palette" role="dialog" aria-modal="true" aria-label="Command palette">
          <label>⌕ <input autoFocus value={paletteQuery} onChange={(event) => setPaletteQuery(event.target.value)} placeholder="Jump to a workspace…" aria-label="Filter commands" /></label>
          <div className="palette-list">{nav.filter((item) => item.label.toLowerCase().includes(paletteQuery.toLowerCase())).map((item) => <button key={item.label} onClick={() => { setTab(item.label); if (item.label === "Reliability Lab") setEnvironment("sandbox"); setPaletteOpen(false); }}><span>{item.icon}</span>{item.label}<kbd>↵</kbd></button>)}
            {[{ label: "Overview", icon: "◉" }, { label: "Toggle color theme", icon: "◐" }].filter((item) => item.label.toLowerCase().includes(paletteQuery.toLowerCase())).map((item) => <button key={item.label} onClick={() => { if (item.label === "Overview") setTab("Overview"); else setTheme(theme === "dark" ? "light" : "dark"); setPaletteOpen(false); }}><span>{item.icon}</span>{item.label}<kbd>↵</kbd></button>)}
          </div>
          <div className="palette-hint"><kbd>Tab</kbd> move <kbd>↵</kbd> open <kbd>Esc</kbd> close</div>
        </section>
      </div>}
      {selected && (
        <div className="drawer-backdrop" onClick={() => setSelected(null)}>
          <aside className="drawer" onClick={(e) => e.stopPropagation()}>
            <div className="drawer-top">
              <div>
                <div className="section-kicker">SOURCE INSPECTOR</div>
                <h2>{selected.title}</h2>
              </div>
              <button className="close" aria-label="Close source inspector" onClick={() => setSelected(null)}>
                ×
              </button>
            </div>
            {selected.id === "about" ? (
              <p className="drawer-notes">{selected.notes}</p>
            ) : (
              <>
                <div className="drawer-city">
                  {selected.municipality}
                  <span>
                    {selected.region}
                    {selected.country ? `, ${selected.country}` : ""}
                  </span>
                </div>
                <div className="drawer-actions">
                  <button
                    className="primary"
                    disabled={busy.includes(selected.id) || selected.checkAvailable === false}
                    title={selected.checkAvailable === false ? "Live checks are available for unchanged bundled sources" : undefined}
                    onClick={() => testSource(selected)}
                  >
                    {busy.includes(selected.id)
                      ? "Checking…"
                      : "↻ Test connection"}
                  </button>
                  <button
                    className="secondary"
                    disabled={
                      !canEngineer || selected.enabled === false ||
                      syncing.includes(selected.id) ||
                      sourceJobs[selected.id]?.state === "queued" ||
                      sourceJobs[selected.id]?.state === "running"
                    }
                    onClick={() => queueSync(selected)}
                  >
                    {syncing.includes(selected.id)
                      ? "Queueing…"
                      : "⇢ Queue sync"}
                  </button>
                  <a
                    className="secondary"
                    href={selected.datasetUrl}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Official dataset ↗
                  </a>
                </div>
                <section className="sync-plan">
                  <div>
                    <div className="section-kicker">INGESTION PLAN</div>
                    <p>
                      Choose a bounded run mode. Full refresh starts at the
                      beginning and never infers deletion from missing rows.
                      Cursor backfills resume in their own checkpoint stream.
                    </p>
                  </div>
                  <div className="sync-plan-fields">
                    <label>
                      Mode
                      <select
                        value={syncMode}
                        onChange={(e) =>
                          setSyncMode(
                            e.target.value as
                              | "snapshot"
                              | "full_refresh"
                              | "backfill",
                          )
                        }
                      >
                        <option value="snapshot">Snapshot</option>
                        <option value="full_refresh">Full refresh</option>
                        <option value="backfill">Cursor backfill</option>
                      </select>
                    </label>
                    <label>
                      Maximum pages
                      <input
                        type="number"
                        min="1"
                        max="10000"
                        value={syncMaxPages}
                        onChange={(e) => setSyncMaxPages(e.target.value)}
                      />
                    </label>
                    <label>
                      Rows per page
                      <input
                        type="number"
                        min="1"
                        max="1000"
                        value={syncPageSize}
                        onChange={(e) => setSyncPageSize(e.target.value)}
                      />
                    </label>
                    {syncMode === "backfill" && (
                      <>
                        <label>
                          Provider cursor
                          <input
                            value={backfillCursor}
                            onChange={(e) => setBackfillCursor(e.target.value)}
                            placeholder="For example 1000"
                          />
                        </label>
                        <label>
                          Backfill stream key
                          <input
                            value={backfillKey}
                            onChange={(e) => setBackfillKey(e.target.value)}
                            placeholder="Generated if blank"
                          />
                        </label>
                      </>
                    )}
                  </div>
                </section>
                <section className="schedule-panel">
                  <div>
                    <div className="section-kicker">
                      SCHEDULED SYNCHRONIZATION
                    </div>
                    <h3>
                      {sourceSchedules[selected.id]?.enabled
                        ? "Schedule active"
                        : sourceSchedules[selected.id]?.configured
                          ? "Schedule paused"
                          : "Configure recurring sync"}
                    </h3>
                    <p>
                      {sourceSchedules[selected.id]?.configured
                        ? `Next due ${date(sourceSchedules[selected.id].nextRunAt)} · last job ${sourceSchedules[selected.id].lastJobId ? `#${sourceSchedules[selected.id].lastJobId}` : "none yet"}`
                        : "Runs bounded pages on a recurring interval. Pause at any time."}
                    </p>
                  </div>
                  <div className="schedule-fields">
                    <label>
                      Every (minutes)
                      <input
                        type="number"
                        min="1"
                        max="43200"
                        value={scheduleInterval}
                        onChange={(e) => setScheduleInterval(e.target.value)}
                      />
                    </label>
                    <label>
                      Maximum pages per run
                      <input
                        type="number"
                        min="1"
                        max="10000"
                        value={scheduleMaxPages}
                        onChange={(e) => setScheduleMaxPages(e.target.value)}
                      />
                    </label>
                    <label>
                      Rows per page
                      <input
                        type="number"
                        min="1"
                        max="1000"
                        value={schedulePageSize}
                        onChange={(e) => setSchedulePageSize(e.target.value)}
                      />
                    </label>
                  </div>
                  {scheduleError && (
                    <p className="schedule-error">{scheduleError}</p>
                  )}
                  <div className="schedule-buttons">
                    <button
                      className="secondary"
                      disabled={!canEngineer || scheduleSaving}
                      onClick={() => saveSchedule(selected, false)}
                    >
                      {scheduleSaving ? "Saving…" : "Save paused"}
                    </button>
                    <button
                      className="primary"
                      disabled={!canEngineer || scheduleSaving}
                      onClick={() => saveSchedule(selected, true)}
                    >
                      {scheduleSaving
                        ? "Saving…"
                        : sourceSchedules[selected.id]?.enabled
                          ? "Update active schedule"
                          : "Save and activate"}
                    </button>
                  </div>
                </section>
                {sourceJobs[selected.id] && (
                  <div
                    className={`sync-state ${sourceJobs[selected.id].state}`}
                  >
                    <b>{sourceJobs[selected.id].state.toUpperCase()}</b>
                    <span>
                      Job #{sourceJobs[selected.id].id} · attempt{" "}
                      {sourceJobs[selected.id].attempts}
                    </span>
                    {sourceJobs[selected.id].errorMessage && (
                      <small>{sourceJobs[selected.id].errorMessage}</small>
                    )}
                    {sourceJobs[selected.id].cancelRequestedAt && (
                      <small>Cancellation requested · waiting for worker</small>
                    )}
                    {(sourceJobs[selected.id].state === "queued" ||
                      sourceJobs[selected.id].state === "running") &&
                      !sourceJobs[selected.id].cancelRequestedAt &&
                      canEngineer && (
                        <button
                          className="text-button"
                          onClick={() => cancelSync(sourceJobs[selected.id])}
                        >
                          Cancel job
                        </button>
                      )}
                    {canEngineer &&
                      sourceJobs[selected.id].state === "failed" && (
                        <button
                          className="text-button"
                          onClick={() => retrySync(sourceJobs[selected.id])}
                        >
                          Retry as new job
                        </button>
                      )}
                  </div>
                )}
                <div className="detail-grid">
                  <Detail label="Provider" value={selected.provider} />
                  <Detail
                    label="Dataset identifier"
                    value={selected.datasetId}
                  />
                  <Detail
                    label="Last observed rows"
                    value={
                      checks[selected.id]?.status === "reachable"
                        ? fmt(checks[selected.id].rows)
                        : "Not measured"
                    }
                  />
                  <Detail
                    label="Last checked"
                    value={date(checks[selected.id]?.observedAt)}
                  />
                  <Detail label="License" value={selected.license} />
                  <Detail label="Coverage" value={selected.coverage} />
                  <Detail
                    label="Historical coverage"
                    value={selected.historicalCoverage}
                  />
                  <Detail
                    label="Publishing frequency"
                    value={selected.frequency}
                  />
                  <Detail
                    label="Source identity strategy"
                    value={selected.identityField}
                  />
                  <Detail
                    label="Incremental sync"
                    value={selected.incrementalField}
                  />
                </div>
                <div className="drawer-section">
                  <h3>Connector response</h3>
                  {checks[selected.id] ? (
                    <>
                      <p className="response-summary">
                        {checks[selected.id].status === "reachable"
                          ? `${fmt(checks[selected.id].rows)} provider rows · ${fmt(checks[selected.id].fieldCount)} fields · ${checks[selected.id].latencyMs} ms`
                          : `Provider check failed: ${checks[selected.id].error}`}
                      </p>
                      {checks[selected.id].status === "reachable" && (
                        <>
                          <p className="muted">Capabilities observed</p>
                          <div className="chips">
                            {checks[selected.id].capabilities?.map((x) => (
                              <span key={x}>{x}</span>
                            ))}
                          </div>
                          <p className="muted">Discovered fields</p>
                          <div className="field-list">
                            {checks[selected.id].fields?.map((x) => (
                              <code key={x}>{x}</code>
                            ))}
                          </div>
                        </>
                      )}
                    </>
                  ) : (
                    <p className="muted">
                      Run a connection test to discover current schema and
                      provider totals.
                    </p>
                  )}
                </div>
                <div className="drawer-section">
                  <h3>Known limitations</h3>
                  <p className="drawer-notes">{selected.notes}</p>
                </div>
                <div className="drawer-bottom">
                  <span>Official API endpoint</span>
                  <code>{selected.endpoint}</code>
                  <a
                    href={selected.metadataEndpoint}
                    target="_blank"
                    rel="noreferrer"
                  >
                    View provider metadata ↗
                  </a>
                </div>
              </>
            )}
          </aside>
        </div>
      )}
    </main>
  );
}
function ConfigurationWorkspace({
  dateRange, setDateRange, environment, setEnvironment, theme, setTheme,
}: {
  dateRange: (typeof dateRanges)[number];
  setDateRange: (value: (typeof dateRanges)[number]) => void;
  environment: "connected" | "sandbox";
  setEnvironment: (value: "connected" | "sandbox") => void;
  theme: "dark" | "light";
  setTheme: (value: "dark" | "light") => void;
}) {
  const [copied, setCopied] = useState(false);
  async function copyView() {
    try {
      await navigator.clipboard.writeText(window.location.href);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch { setCopied(false); }
  }
  return <section className="settings-workspace">
    <div className="panel-heading"><div><div className="section-kicker">WORKSPACE PREFERENCES</div><h2>Configuration</h2><p>Set the context and appearance for this browser workspace.</p></div><span className="subtle-pill">SAVED IN THIS BROWSER</span></div>
    <div className="settings-grid">
      <article className="settings-card"><div className="section-kicker">DATA CONTEXT</div><h3>Environment</h3><p>Choose between the connected deployment and the isolated, local-only reliability sandbox.</p><label>Workspace context<select value={environment} onChange={(event) => setEnvironment(event.target.value as "connected" | "sandbox")}><option value="connected">Connected workspace</option><option value="sandbox">Isolated reliability sandbox</option></select></label><div className="settings-note">The connected workspace uses the deployment’s configured API. The sandbox runs scenarios in this page and does not send changes to that API.</div></article>
      <article className="settings-card"><div className="section-kicker">ANALYTICS DEFAULT</div><h3>Date range</h3><p>The selected range filters the loaded run and permit rows and is included in the shareable page URL.</p><label>Default range<select value={dateRange} onChange={(event) => setDateRange(event.target.value as (typeof dateRanges)[number])}>{dateRanges.map((range) => <option key={range}>{range}</option>)}</select></label></article>
      <article className="settings-card"><div className="section-kicker">DISPLAY</div><h3>Color theme</h3><p>Choose a comfortable contrast theme. Your choice is saved in this browser.</p><div className="theme-options"><button className={theme === "dark" ? "selected" : ""} onClick={() => setTheme("dark")}>◐ Dark</button><button className={theme === "light" ? "selected" : ""} onClick={() => setTheme("light")}>☼ Light</button></div></article>
      <article className="settings-card"><div className="section-kicker">SHARING</div><h3>Share this view</h3><p>Copy the current workspace, date range and applied source or permit filters as a URL.</p><button className="secondary" onClick={copyView}>↗ {copied ? "Link copied" : "Copy view link"}</button><small className="settings-note">Keyboard shortcut: <kbd>⌘ K</kbd> or <kbd>Ctrl K</kbd> opens workspace search.</small></article>
    </div>
  </section>;
}

const faultScenarios = [
  { id: "unavailable", title: "Source unavailable", description: "Simulate a connector timeout and check the expected alert path." },
  { id: "latency", title: "Elevated latency", description: "Simulate delayed responses and observe the degraded-state workflow." },
  { id: "schema", title: "Schema drift", description: "Simulate a removed required field and review the approval path." },
  { id: "quality", title: "Quality regression", description: "Simulate a rise in validation failures and inspect triage steps." },
];
function ReliabilityLab() {
  const [selectedFaults, setSelectedFaults] = useState<string[]>([]);
  const [activeFaults, setActiveFaults] = useState<string[]>([]);
  const [severity, setSeverity] = useState("warning");
  const [lastAction, setLastAction] = useState("No scenario has been run in this browser session.");
  function inject() {
    if (!selectedFaults.length) return;
    setActiveFaults(selectedFaults);
    setLastAction(`Injected ${selectedFaults.length} local scenario${selectedFaults.length === 1 ? "" : "s"} at ${new Date().toLocaleTimeString()}.`);
  }
  function recover() {
    setActiveFaults([]);
    setSelectedFaults([]);
    setLastAction(`Sandbox reset at ${new Date().toLocaleTimeString()}.`);
  }
  return <section className="lab-workspace">
    <div className="lab-banner"><span>⚗</span><div><b>Isolated reliability sandbox</b><p>Scenarios change only this browser workspace. They do not contact sources, alter stored data, or create real incidents.</p></div><strong>LOCAL SIMULATION</strong></div>
    <div className="panel-heading"><div><div className="section-kicker">FAULT INJECTION AND RELIABILITY</div><h2>Exercise failure and recovery paths</h2><p>Select scenarios, inject them into the local simulator, then reset to verify recovery.</p></div><span className="subtle-pill">{activeFaults.length ? `${activeFaults.length} ACTIVE SCENARIOS` : "ALL SYSTEMS NOMINAL"}</span></div>
    <div className="lab-controls"><label>Simulated incident severity<select value={severity} onChange={(event) => setSeverity(event.target.value)}><option>info</option><option>warning</option><option>error</option><option>critical</option></select></label><span className={`severity-tag ${activeFaults.length ? severity : "healthy"}`}>{activeFaults.length ? severity.toUpperCase() : "NOMINAL"}</span></div>
    <div className="fault-grid">{faultScenarios.map((fault) => { const selected = selectedFaults.includes(fault.id); const active = activeFaults.includes(fault.id); return <label className={`fault-card ${active ? "fault-active" : ""}`} key={fault.id}><input type="checkbox" checked={selected} onChange={() => setSelectedFaults((current) => selected ? current.filter((id) => id !== fault.id) : [...current, fault.id])} /><span className="fault-state">{active ? "INJECTED" : selected ? "SELECTED" : "READY"}</span><b>{fault.title}</b><p>{fault.description}</p><small>{active ? `Expected response: ${severity} incident and operator review` : "No real service will be changed"}</small></label>; })}</div>
    <div className="lab-actions"><button className="primary" disabled={!selectedFaults.length} onClick={inject}>⚡ Inject selected scenarios</button><button className="secondary" disabled={!activeFaults.length && !selectedFaults.length} onClick={recover}>Reset sandbox</button><span>{lastAction}</span></div>
    <section className="lab-timeline"><div className="section-kicker">SANDBOX EVENT LOG</div>{activeFaults.length ? activeFaults.map((id) => <div className="lab-event" key={id}><i className={severity} /><span><b>{faultScenarios.find((fault) => fault.id === id)?.title}</b><small>Simulated {severity} condition · expected alert and triage workflow</small></span><em>ACTIVE</em></div>) : <p>Choose one or more failure modes to populate the local event log. Reset clears all simulated conditions.</p>}</section>
  </section>;
}

function LoginPanel({
  error,
  onLogin,
}: {
  error: string;
  onLogin: (username: string, password: string) => Promise<void>;
}) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setMessage("");
    try {
      await onLogin(username, password);
    } catch (e) {
      setMessage(e instanceof Error ? e.message : "Sign in failed");
    } finally {
      setBusy(false);
    }
  }
  return (
    <main className="auth-shell">
      <form className="auth-card" onSubmit={submit}>
        <div className="auth-mark">
          P<span>·</span>
        </div>
        <div className="section-kicker">PERMITSIGNAL · SECURE WORKSPACE</div>
        <h1>Sign in</h1>
        <p>
          Use your assigned workspace account to access municipal permit
          operations.
        </p>
        <label>
          Username
          <input
            autoComplete="username"
            required
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </label>
        <label>
          Password
          <input
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        {message && <div className="alert error">{message}</div>}
        {error && !message && <div className="alert error">{error}</div>}
        <button className="primary" disabled={busy}>
          {busy ? "Checking credentials…" : "Sign in securely"}
        </button>
        <small>
          Sessions expire after eight hours and are revoked when you sign out.
        </small>
      </form>
    </main>
  );
}
function Metric({
  label,
  value,
  foot,
  icon,
  alert = false,
}: {
  label: string;
  value: string;
  foot: string;
  icon: string;
  alert?: boolean;
}) {
  return (
    <article className="metric">
      <div className="metric-title">
        {label}
        <span>{icon}</span>
      </div>
      <div className={`metric-value ${alert ? "warn" : ""}`}>{value}</div>
      <div className="metric-foot">{foot}</div>
      <div className="metric-accent">
        <i style={{ width: alert ? "72%" : "22%" }} />
      </div>
    </article>
  );
}
function Detail({ label, value }: { label: string; value: string }) {
  return (
    <div className="detail">
      <small>{label}</small>
      <span>{value}</span>
    </div>
  );
}
function EmptyWorkspace({
  icon,
  title,
  body,
  action,
  actionLabel,
}: {
  icon: string;
  title: string;
  body: string;
  action: () => void;
  actionLabel: string;
}) {
  return (
    <div className="empty-workspace">
      <span className="empty-icon">{icon}</span>
      <div className="section-kicker">NO STORED MEASUREMENTS</div>
      <h2>{title}</h2>
      <p>{body}</p>
      <button className="secondary" onClick={action}>
        {actionLabel} →
      </button>
    </div>
  );
}
function OperationalTable({
  title,
  description,
  headers,
  rows,
  error,
  loading,
  more,
  onMore,
  actionLabel,
  onAction,
  extraActionLabel, onExtraAction,
}: {
  title: string;
  description: string;
  headers: string[];
  rows: string[][];
  error: string;
  loading: boolean;
  more: boolean;
  onMore: () => void;
  actionLabel?: string;
  onAction?: (index: number) => void;
  extraActionLabel?: string; onExtraAction?: (index: number) => void;
}) {
  return (
    <section className="operational-table">
      <div className="panel-heading">
        <div>
          <div className="section-kicker">STORED LOCAL DATA</div>
          <h2>{title}</h2>
          <p>{description}</p>
        </div>
        <span className="subtle-pill">
          {loading ? "LOADING" : `${rows.length} ROWS`}
        </span>
      </div>
      {error ? (
        <div className="empty">{error}</div>
      ) : loading ? (
        <div className="empty">Loading stored data…</div>
      ) : rows.length === 0 ? (
        <div className="empty">No stored rows.</div>
      ) : (
        <div className="operational-scroll">
          <table>
            <thead>
              <tr>
                {headers.map((h) => (
                  <th key={h}>{h}</th>
                ))}
                {actionLabel && <th>ACTION</th>}
                {extraActionLabel && <th>COMPARE</th>}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, i) => (
                <tr key={`${i}-${row[0]}`}>
                  {row.map((v, j) => (
                    <td key={j}>{v}</td>
                  ))}
                  {actionLabel && (
                    <td>
                      <button
                        className="text-button"
                        onClick={() => onAction?.(i)}
                      >
                        {actionLabel} ↗
                      </button>
                    </td>
                  )}
                  {extraActionLabel && <td><button className="text-button" onClick={() => onExtraAction?.(i)}>{extraActionLabel}</button></td>}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {more && (
        <div className="table-more">
          <button className="secondary" onClick={onMore}>
            Load next page →
          </button>
        </div>
      )}
    </section>
  );
}
function LineageView({
  data,
  selection,
  loading,
  error,
  onBrowse,
}: {
  data: LineageData | null;
  selection: { sourceId: string; recordId: string } | null;
  loading: boolean;
  error: string;
  onBrowse: () => void;
}) {
  if (!selection)
    return (
      <div className="empty-workspace">
        <span className="empty-icon">⤳</span>
        <div className="section-kicker">RECORD PROVENANCE</div>
        <h2>Choose a canonical permit to trace</h2>
        <p>
          Open a stored permit summary, then choose Trace to view its field
          mappings, validation findings, processing run, and retained raw page
          reference.
        </p>
        <button className="secondary" onClick={onBrowse}>
          Open permit explorer →
        </button>
      </div>
    );
  if (error)
    return (
      <div className="empty-workspace">
        <span className="empty-icon">!</span>
        <h2>Lineage could not be loaded</h2>
        <p>{error}</p>
        <button className="secondary" onClick={onBrowse}>
          Back to permit explorer →
        </button>
      </div>
    );
  if (loading || !data)
    return <div className="empty">Loading record lineage…</div>;
  const r = data.record;
  return (
    <div className="lineage-workspace">
      <div className="lineage-heading">
        <div>
          <div className="section-kicker">CANONICAL RECORD TRACE</div>
          <h2>{r.permitNumber || "Permit number unavailable"}</h2>
          <p>
            {r.municipalityId} · {r.sourceId} / {r.sourceRecordId}
          </p>
        </div>
        <button className="secondary" onClick={onBrowse}>
          ← Permit explorer
        </button>
      </div>
      <LineageGraph source={r.sourceId} run={data.processingRun.id} mappings={r.fieldLineage || {}} />
      <div className="lineage-metrics">
        <div>
          <small>CONFIDENCE</small>
          <b>
            {r.confidence?.score == null
              ? "Unscored"
              : `${r.confidence.score.toFixed(1)} / 100`}
          </b>
          <span>
            {r.confidence?.methodologyVersion || "Methodology unavailable"}
          </span>
        </div>
        <div>
          <small>MAPPING VERSION</small>
          <b>{r.mappingVersion}</b>
          <span>Contract {r.contractVersion}</span>
        </div>
        <div>
          <small>PROCESSING RUN</small>
          <b>{data.processingRun.state.toUpperCase()}</b>
          <span>
            {data.processingRun.mode} · {date(data.processingRun.startedAt)}
          </span>
        </div>
        <div>
          <small>FIELD MAPPINGS</small>
          <b>{Object.keys(r.fieldLineage || {}).length}</b>
          <span>Original values are hidden in this view</span>
        </div>
      </div>
      <section className="lineage-panel">
        <div className="section-kicker">RAW SOURCE CAPTURE</div>
        {data.rawArtifact ? (
          <>
            <h3>
              Page {data.rawArtifact.pageNumber} · {data.rawArtifact.sourceId}
            </h3>
            <p>
              Retrieved {date(data.rawArtifact.createdAt)} ·{" "}
              {fmt(data.rawArtifact.byteLength)} bytes · SHA-256 digest recorded
            </p>
            <code className="lineage-object">{data.rawArtifact.objectKey}</code>
            <div className="lineage-digest">
              <small>SHA-256</small>
              <code>{data.rawArtifact.sha256}</code>
            </div>
            <p className="muted">
              Replays verify the object's length and digest before decoding. The
              raw response is retained in object storage and is not returned by
              this endpoint.
            </p>
          </>
        ) : (
          <>
            <h3>No exact raw page reference</h3>
            <p>
              This record predates page-level lineage or its run captured
              multiple pages before the reference was added. The stored record
              is still linked to its processing run.
            </p>
          </>
        )}
        {data.sourceRun && data.sourceRun.id !== data.processingRun.id && (
          <p className="lineage-replay">
            The record was reprocessed by run {data.processingRun.id}; its
            retained source page belongs to run {data.sourceRun.id}.
          </p>
        )}
      </section>
      <div className="lineage-columns">
        <section className="lineage-panel">
          <div className="section-kicker">FIELD-LEVEL TRANSFORMATIONS</div>
          <h3>Canonical field provenance</h3>
          {Object.keys(r.fieldLineage || {}).length === 0 ? (
            <p className="muted">No field mapping lineage was stored.</p>
          ) : (
            <div className="lineage-map-list">
              {Object.entries(r.fieldLineage).map(([field, item]) => (
                <div key={field}>
                  <b>{field}</b>
                  <span>← {item.sourceField}</span>
                  <small>
                    {item.transformationId} · mapping {item.mappingVersion}
                  </small>
                </div>
              ))}
            </div>
          )}
        </section>
        <section className="lineage-panel">
          <div className="section-kicker">QUALITY FINDINGS</div>
          <h3>{r.violations?.length || 0} stored findings</h3>
          {!r.violations?.length ? (
            <p className="muted">
              No validation findings were stored for this record.
            </p>
          ) : (
            <div className="lineage-findings">
              {r.violations.map((finding, index) => (
                <article key={`${finding.ruleId}-${index}`}>
                  <span className={`quality-severity ${finding.severity}`}>
                    {finding.severity.toUpperCase()}
                  </span>
                  <b>{finding.ruleId}</b>
                  <p>{finding.explanation}</p>
                  <small>
                    {finding.field || "Record"} · {finding.resolutionStatus} ·
                    rule {finding.ruleVersion}
                  </small>
                </article>
              ))}
            </div>
          )}
        </section>
      </div>
      <section className="lineage-panel">
        <div className="section-kicker">CONTENT IDENTITY</div>
        <div className="lineage-digest">
          <small>FINGERPRINT</small>
          <code>{r.contentFingerprint}</code>
        </div>
        <p className="muted">
          Last seen {date(r.lastSeenAt)}. Field-level original values and full
          raw records are omitted from the browser view.
        </p>
      </section>
    </div>
  );
}
function ReportsView() {
  const [report, setReport] = useState<QualityReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    setLoading(true);
    setError("");
    fetch("/api/operations/reports/quality")
      .then(async (r) => {
        const d = await r.json();
        if (!r.ok)
          throw new Error(d.error || "Quality report could not be loaded");
        return d as QualityReport;
      })
      .then(setReport)
      .catch((e) =>
        setError(
          e instanceof Error ? e.message : "Quality report could not be loaded",
        ),
      )
      .finally(() => setLoading(false));
  }, [refresh]);
  function save(filename: string, type: string, body: string) {
    const url = URL.createObjectURL(new Blob([body], { type }));
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  function exportJSON() {
    if (report)
      save(
        "permitsignal-quality-snapshot.json",
        "application/json",
        JSON.stringify(report, null, 2),
      );
  }
  function exportCSV() {
    if (!report) return;
    const cell = (value: unknown) => {
      let text = String(value ?? "");
      if (typeof value === "string" && /^[=+\-@]/.test(text)) text = `'${text}`;
      return `"${text.replaceAll('"', '""')}"`;
    };
    const columns = [
      "source_id",
      "municipality_id",
      "record_count",
      "scored_record_count",
      "unscored_record_count",
      "low_confidence_count",
      "average_confidence",
      "last_seen_at",
    ];
    const lines = [
      columns.map(cell).join(","),
      ...report.sources.map((s) =>
        [
          s.sourceId,
          s.municipalityId,
          s.recordCount,
          s.scoredRecordCount,
          s.unscoredRecordCount,
          s.lowConfidenceCount,
          s.averageConfidence ?? "",
          s.lastSeenAt ?? "",
        ]
          .map(cell)
          .join(","),
      ),
    ];
    save(
      "permitsignal-quality-by-source.csv",
      "text/csv;charset=utf-8",
      lines.join("\r\n"),
    );
  }
  return (
    <div className="report-workspace">
      <div className="report-intro">
        <div>
          <div className="section-kicker">
            REPRODUCIBLE OPERATIONAL SNAPSHOT
          </div>
          <h2>Data quality report</h2>
          <p>
            {report
              ? `Generated ${date(report.generatedAt)} · ${report.scope}`
              : loading
                ? "Reading the operational database…"
                : "Stored quality report"}
          </p>
        </div>
        <div className="report-tools">
          <button
            className="secondary"
            disabled={loading}
            onClick={() => setRefresh((x) => x + 1)}
          >
            ↻ Refresh
          </button>
          <button className="secondary" disabled={!report} onClick={exportCSV}>
            ↓ Export CSV
          </button>
          <button className="primary" disabled={!report} onClick={exportJSON}>
            ↓ Export JSON
          </button>
        </div>
      </div>
      <ReportSnapshots />
      {error ? (
        <div className="alert error">
          <span>!</span>
          {error}
          <button onClick={() => setRefresh((x) => x + 1)}>Retry</button>
        </div>
      ) : loading ? (
        <div className="empty">Preparing the current database snapshot…</div>
      ) : (
        report && (
          <>
            <div className="report-disclaimer">
              CURRENT STORED STATE{" "}
              <span>
                These counts describe records currently in PostgreSQL. They are
                not a historical trend, prediction, or provider-reported total.
              </span>
            </div>
            <div className="report-metrics">
              <div>
                <small>CANONICAL RECORDS</small>
                <b>{fmt(report.totals.recordCount)}</b>
              </div>
              <div>
                <small>SCORED RECORDS</small>
                <b>{fmt(report.totals.scoredRecordCount)}</b>
                <span>{fmt(report.totals.unscoredRecordCount)} unscored</span>
              </div>
              <div>
                <small>AVERAGE CONFIDENCE</small>
                <b>
                  {report.totals.averageConfidence == null
                    ? "—"
                    : `${report.totals.averageConfidence.toFixed(1)} / 100`}
                </b>
              </div>
              <div>
                <small>SOURCE DATASETS</small>
                <b>{report.sources.length}</b>
                <span>with stored canonical records</span>
              </div>
            </div>
            <div className="report-columns">
              <section className="report-panel">
                <div className="section-kicker">RECORDS BY SOURCE</div>
                <h3>Municipal coverage</h3>
                {report.sources.length === 0 ? (
                  <p className="muted">No canonical records are stored yet.</p>
                ) : (
                  <div className="report-table-wrap">
                    <table>
                      <thead>
                        <tr>
                          <th>Source</th>
                          <th>Municipality</th>
                          <th>Records</th>
                          <th>Low confidence</th>
                          <th>Average</th>
                          <th>Last seen</th>
                        </tr>
                      </thead>
                      <tbody>
                        {report.sources.map((s) => (
                          <tr key={s.sourceId}>
                            <td>{s.sourceId}</td>
                            <td>{s.municipalityId}</td>
                            <td>{fmt(s.recordCount)}</td>
                            <td>{fmt(s.lowConfidenceCount)}</td>
                            <td>
                              {s.averageConfidence == null
                                ? "—"
                                : s.averageConfidence.toFixed(1)}
                            </td>
                            <td>{date(s.lastSeenAt || undefined)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>
              <section className="report-panel">
                <div className="section-kicker">STORED VALIDATION FINDINGS</div>
                <h3>Findings by severity</h3>
                {Object.keys(report.violationsBySeverity).length === 0 ? (
                  <p className="muted">No validation findings are stored.</p>
                ) : (
                  <div className="report-counts">
                    {Object.entries(report.violationsBySeverity).map(
                      ([key, value]) => (
                        <div key={key}>
                          <span className={`quality-severity ${key}`}>
                            {key.toUpperCase()}
                          </span>
                          <b>{fmt(value)}</b>
                        </div>
                      ),
                    )}
                  </div>
                )}
                <div className="section-kicker report-run-kicker">
                  INGESTION RUNS
                </div>
                <h3>Runs by state</h3>
                {Object.keys(report.runsByState).length === 0 ? (
                  <p className="muted">No runs are stored.</p>
                ) : (
                  <div className="report-counts">
                    {Object.entries(report.runsByState).map(([key, value]) => (
                      <div key={key}>
                        <span
                          className={`incident-status ${key === "failed" ? "open" : "resolved"}`}
                        >
                          {key.toUpperCase()}
                        </span>
                        <b>{fmt(value)}</b>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </div>
            <p className="report-footnote">
              CSV includes per-source summaries. JSON includes run-state counts,
              severity counts, overall totals, and the generation timestamp.
              Neither export contains full permit records or raw payloads.
            </p>
          </>
        )
      )}
    </div>
  );
}
function SchemaView({
  sources,
  checks,
  onInspect,
}: {
  sources: Source[];
  checks: Record<string, Observation>;
  onInspect: (s: Source) => void;
}) {
  const [items, setItems] = useState<StoredSchema[]>([]);
  const [diffs, setDiffs] = useState<Record<string, SchemaDiff>>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    setLoading(true);
    setError("");
    fetch("/api/operations/schemas")
      .then(async (r) => {
        const d = await r.json();
        if (!r.ok)
          throw new Error(
            d.error || "Stored schema history could not be loaded",
          );
        return d;
      })
      .then((d) => setItems(d.items || []))
      .catch((e) =>
        setError(
          e instanceof Error
            ? e.message
            : "Stored schema history could not be loaded",
        ),
      )
      .finally(() => setLoading(false));
  }, [refresh]);
  useEffect(() => {
    const sourceIds = [...new Set(items.map((x) => x.sourceId))];
    sourceIds.forEach((id) =>
      fetch(`/api/operations/schemas/${encodeURIComponent(id)}/diff`)
        .then(async (r) => {
          const d = await r.json();
          if (!r.ok)
            throw new Error(d.error || "Schema comparison unavailable");
          return d as SchemaDiff;
        })
        .then((d) => setDiffs((previous) => ({ ...previous, [id]: d })))
        .catch(() => {}),
    );
  }, [items]);
  const grouped = new Map<string, StoredSchema[]>();
  for (const item of items) {
    const list = grouped.get(item.sourceId) || [];
    list.push(item);
    grouped.set(item.sourceId, list);
  }
  const inspected = sources.filter((s) => checks[s.id]?.status === "reachable");
  return (
    <div className="schema-workspace">
      <div className="schema-intro">
        <div>
          <div className="section-kicker">DURABLE SCHEMA SNAPSHOTS</div>
          <h2>
            {loading
              ? "Loading stored schemas…"
              : `${items.length} stored snapshots`}
          </h2>
          <p>
            Up to 200 newest provider snapshots captured during ingestion runs.
            Comparisons use available provider field detail; snapshots without
            field detail are labeled.
          </p>
        </div>
        <button
          className="secondary"
          disabled={loading}
          onClick={() => setRefresh((x) => x + 1)}
        >
          ↻ Refresh
        </button>
      </div>
      {error && (
        <div className="alert error">
          <span>!</span>
          {error}
          <button onClick={() => setRefresh((x) => x + 1)}>Retry</button>
        </div>
      )}
      {loading ? (
        <div className="empty">Reading persisted schema snapshots…</div>
      ) : items.length === 0 ? (
        <div className="empty">
          No ingestion schema snapshots are stored yet. Run a source
          synchronization to capture provider metadata.
        </div>
      ) : (
        Array.from(grouped.entries()).map(([sourceId, history]) => {
          const source = sources.find((s) => s.id === sourceId);
          const latest = history[0];
          const diff = diffs[sourceId];
          return (
            <article className="schema-card" key={sourceId}>
              <div className="schema-card-top">
                <div>
                  <b>{latest.municipality}</b>
                  <small>
                    {source?.title || sourceId} · {latest.provider} · latest{" "}
                    {date(latest.observedAt)}
                  </small>
                </div>
                <span>
                  {history.length} recent snapshot
                  {history.length === 1 ? "" : "s"}
                </span>
                {source && (
                  <button
                    className="text-button"
                    onClick={() => onInspect(source)}
                  >
                    Source details ↗
                  </button>
                )}
              </div>
              <div className="schema-fields">
                {latest.fieldDetailAvailable ? (
                  latest.fields.slice(0, 12).map((f) => (
                    <code key={f.name}>
                      {f.name}
                      {f.type ? ` · ${f.type}` : ""}
                    </code>
                  ))
                ) : (
                  <span className="muted">
                    Field detail unavailable in stored {latest.provider}{" "}
                    metadata.
                  </span>
                )}
                {latest.fields.length > 12 && (
                  <span>+{latest.fields.length - 12} more</span>
                )}
              </div>
              <div className="schema-history">
                <div className="section-kicker">RECENT SNAPSHOT HISTORY</div>
                {history.map((snapshot) => (
                  <div key={snapshot.id}>
                    <span>{date(snapshot.observedAt)}</span>
                    <code>{snapshot.sha256.slice(0, 16)}…</code>
                    <small>
                      {snapshot.runId
                        ? `run ${snapshot.runId.slice(0, 8)}`
                        : "run unavailable"}{" "}
                      ·{" "}
                      {snapshot.fields.length
                        ? `${snapshot.fields.length} fields`
                        : "no parsed field list"}
                    </small>
                  </div>
                ))}
              </div>
              {history.length > 1 && (
                <div className="schema-diff">
                  <div className="section-kicker">
                    LATEST CHANGE ·{" "}
                    {diff?.risk?.replaceAll("_", " ").toUpperCase() ||
                      "COMPARING"}
                  </div>
                  {!diff ? (
                    <p className="muted">Loading comparison…</p>
                  ) : !diff.comparisonAvailable ? (
                    <p className="muted">
                      Field-level comparison is unavailable because one or both
                      snapshots lack parsed provider fields.
                    </p>
                  ) : diff.changes.length === 0 ? (
                    <p className="muted">
                      No field changes between the latest two distinct
                      snapshots.
                    </p>
                  ) : (
                    diff.changes.map((change, index) => (
                      <div key={`${change.name}-${index}`}>
                        <b>{change.name}</b>
                        <span>{change.kind.replaceAll("_", " ")}</span>
                        <small>
                          {change.before?.type || "—"} →{" "}
                          {change.after?.type || "—"}
                        </small>
                      </div>
                    ))
                  )}
                </div>
              )}
            </article>
          );
        })
      )}
      {inspected.length > 0 && (
        <p className="schema-live-note">
          {inspected.length} additional live{" "}
          {inspected.length === 1 ? "check is" : "checks are"} available in the
          source
          details. Live checks are browser-local and are not included in the
          durable snapshot history.
        </p>
      )}
    </div>
  );
}
function DuplicateReviewView({
  canEngineer,
  canReview,
}: {
  canEngineer: boolean;
  canReview: boolean;
}) {
  const [status, setStatus] = useState("pending");
  const [items, setItems] = useState<DuplicateReview[]>([]);
  const [loading, setLoading] = useState(true);
  const [discovering, setDiscovering] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [saving, setSaving] = useState<number | null>(null);
  const [notes, setNotes] = useState<Record<number, string>>({});
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    setLoading(true);
    fetch(`/api/operations/duplicates?status=${status}&limit=100`)
      .then(async (r) => {
        const d = await r.json();
        if (!r.ok)
          throw new Error(
            d.error || "Duplicate candidates could not be loaded",
          );
        return d;
      })
      .then((d) => {
        setItems(d.items || []);
        setError("");
      })
      .catch((e) =>
        setError(
          e instanceof Error
            ? e.message
            : "Duplicate candidates could not be loaded",
        ),
      )
      .finally(() => setLoading(false));
  }, [status, refresh]);
  async function discover() {
    setDiscovering(true);
    setError("");
    setNotice("");
    try {
      const r = await fetch("/api/operations/duplicates", { method: "POST" });
      const d = await r.json();
      if (!r.ok) throw new Error(d.error || "Candidate discovery failed");
      setNotice(
        `${d.candidatesObserved} candidate observations processed with ${d.algorithmVersion}.`,
      );
      setRefresh((x) => x + 1);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Candidate discovery failed");
    } finally {
      setDiscovering(false);
    }
  }
  async function decide(item: DuplicateReview, next: string) {
    setSaving(item.id);
    setError("");
    try {
      const r = await fetch(`/api/operations/duplicates/${item.id}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ status: next, notes: notes[item.id] || "" }),
      });
      const d = await r.json();
      if (!r.ok)
        throw new Error(d.error || "Review decision could not be saved");
      setRefresh((x) => x + 1);
    } catch (e) {
      setError(
        e instanceof Error ? e.message : "Review decision could not be saved",
      );
    } finally {
      setSaving(null);
    }
  }
  const decisions = [
    ["confirmed_duplicate", "Confirm duplicate"],
    ["legitimate_revision", "Legitimate revision"],
    ["related_distinct", "Related, distinct permits"],
    ["conflicting_representation", "Conflicting representations"],
    ["dismissed", "Dismiss"],
  ];
  return (
    <div className="duplicate-workspace">
      <div className="schema-intro">
        <div>
          <div className="section-kicker">
            HUMAN ENTITY REVIEW · BLOCKING-V1
          </div>
          <h2>
            {loading
              ? "Loading candidates…"
              : `${items.length} ${status === "pending" ? "pending candidates" : "reviewed candidates"}`}
          </h2>
          <p>
            Candidate blocking uses matching permit numbers or parcel IDs plus a
            date or category signal. The displayed score is a deterministic
            review priority, not a probability. An address match alone never
            creates a candidate; no records are merged automatically.
          </p>
        </div>
        <div className="duplicate-tools">
          <button
            className="secondary"
            onClick={() => setStatus(status === "pending" ? "all" : "pending")}
          >
            {status === "pending" ? "Show reviewed" : "Show pending"}
          </button>
          {canEngineer && (
            <button
              className="primary"
              disabled={discovering}
              onClick={discover}
            >
              {discovering
                ? "Comparing stored records…"
                : "Discover candidates"}
            </button>
          )}
        </div>
      </div>
      {notice && <div className="alert success">{notice}</div>}
      {error && (
        <div className="alert error">
          <span>!</span>
          {error}
        </div>
      )}
      {loading ? (
        <div className="empty">Loading stored candidate reviews…</div>
      ) : items.length === 0 ? (
        <div className="empty-workspace compact">
          <span className="empty-icon">⇄</span>
          <h2>No {status === "pending" ? "pending" : "reviewed"} candidates</h2>
          <p>
            {canEngineer
              ? "Run candidate discovery to compare stored permits using conservative identity blocks."
              : "A data engineer can run candidate discovery when new permit records are available."}
          </p>
        </div>
      ) : (
        items.map((item) => (
          <article className="duplicate-card" key={item.id}>
            <div className="duplicate-card-head">
              <div>
                <div className="section-kicker">
                  CANDIDATE #{item.id} · PRIORITY {item.score.toFixed(0)} / 100
                </div>
                <h3>
                  {item.leftPermitNumber || "Permit number unavailable"}{" "}
                  <span>↔</span>{" "}
                  {item.rightPermitNumber || "Permit number unavailable"}
                </h3>
                <p>
                  {item.leftMunicipalityId} · {item.leftSourceId}/
                  {item.leftRecordId} <span>against</span> {item.rightSourceId}/
                  {item.rightRecordId}
                </p>
              </div>
              <span
                className={`incident-status ${item.status === "pending" ? "open" : "resolved"}`}
              >
                {item.status.replaceAll("_", " ").toUpperCase()}
              </span>
            </div>
            <div className="duplicate-records">
              <div>
                <small>LEFT RECORD</small>
                <b>{item.leftCategory || "Unmapped category"}</b>
                <span>
                  Issued {item.leftIssuanceDate || "date unavailable"}
                </span>
              </div>
              <div>
                <small>RIGHT RECORD</small>
                <b>{item.rightCategory || "Unmapped category"}</b>
                <span>
                  Issued {item.rightIssuanceDate || "date unavailable"}
                </span>
              </div>
            </div>
            <div className="duplicate-evidence">
              {Object.entries(item.evidence)
                .filter(
                  ([key, value]) =>
                    value && key !== "addressUsedForAutomaticMatching",
                )
                .map(([key]) => (
                  <span key={key}>
                    {key
                      .replace(/([A-Z])/g, " $1")
                      .replace(/^./, (s) => s.toUpperCase())}
                  </span>
                ))}
              <small>
                Algorithm {item.algorithmVersion} · first seen{" "}
                {date(item.firstObservedAt)}
              </small>
            </div>
            {item.status === "pending" && canReview ? (
              <>
                <label className="duplicate-notes">
                  Review notes{" "}
                  <textarea
                    maxLength={2000}
                    value={notes[item.id] ?? item.notes}
                    onChange={(e) =>
                      setNotes((previous) => ({
                        ...previous,
                        [item.id]: e.target.value,
                      }))
                    }
                    placeholder="Record why this match is or is not a duplicate…"
                  />
                </label>
                <div className="duplicate-decisions">
                  {decisions.map(([value, label]) => (
                    <button
                      key={value}
                      disabled={saving === item.id}
                      className={
                        value === "confirmed_duplicate"
                          ? "primary"
                          : "secondary"
                      }
                      onClick={() => decide(item, value)}
                    >
                      {saving === item.id ? "Saving…" : label}
                    </button>
                  ))}
                </div>
              </>
            ) : (
              item.status !== "pending" && (
                <p className="duplicate-reviewed">
                  Reviewed {date(item.reviewedAt || undefined)} by{" "}
                  {item.reviewedBy || "unknown"}
                  {item.notes ? ` · ${item.notes}` : ""}
                </p>
              )
            )}
          </article>
        ))
      )}
    </div>
  );
}
function IncidentView({ canReview }: { canReview: boolean }) {
  const [status, setStatus] = useState<
    "open" | "acknowledged" | "resolved" | "all"
  >("open");
  const [items, setItems] = useState<Incident[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState<number | null>(null);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    setLoading(true);
    fetch(`/api/operations/incidents?status=${status}&limit=100`)
      .then(async (r) => {
        const d = await r.json();
        if (!r.ok) throw new Error(d.error || "Incidents could not be loaded");
        return d;
      })
      .then((d) => {
        setItems(d.items || []);
        setError("");
      })
      .catch((e) =>
        setError(
          e instanceof Error ? e.message : "Incidents could not be loaded",
        ),
      )
      .finally(() => setLoading(false));
  }, [status, refresh]);
  async function update(item: Incident, body: Record<string, unknown>) {
    setSaving(item.id);
    setError("");
    try {
      const r = await fetch(`/api/operations/incidents/${item.id}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      const d = await r.json();
      if (!r.ok) throw new Error(d.error || "Incident update failed");
      setRefresh((x) => x + 1);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Incident update failed");
    } finally {
      setSaving(null);
    }
  }
  return (
    <div className="incident-workspace">
      <div className="schema-intro">
        <div>
          <div className="section-kicker">OPERATIONAL INCIDENTS</div>
          <h2>
            {loading
              ? "Loading incidents…"
              : `${items.length} ${status === "all" ? "" : status + " "}${items.length === 1 ? "incident" : "incidents"}`}
          </h2>
          <p>
            Worker failures are deduplicated by job and retained with an audit
            trail. Changes below update the operational incident record.
          </p>
        </div>
        <div className="incident-filters">
          {(["open", "acknowledged", "resolved", "all"] as const).map((x) => (
            <button
              key={x}
              className={status === x ? "on" : ""}
              onClick={() => setStatus(x)}
            >
              {x}
            </button>
          ))}
        </div>
      </div>
      {error && (
        <div className="alert error">
          <span>!</span>
          {error}
        </div>
      )}
      {loading ? (
        <div className="empty">Loading stored incidents…</div>
      ) : items.length === 0 ? (
        <div className="empty-workspace compact">
          <span className="empty-icon">△</span>
          <h2>No {status === "all" ? "incidents" : status + " incidents"}</h2>
          <p>
            Incident records appear when monitored ingestion jobs fail or
            another operational rule opens an incident.
          </p>
        </div>
      ) : (
        items.map((item) => (
          <article className="incident-row" key={item.id}>
            <span className={`incident-icon ${item.severity}`}>!</span>
            <span className="incident-main">
              <b>
                {item.municipality || item.sourceId || "Platform"} ·{" "}
                {item.title}
              </b>
              <small>
                {item.kind.replaceAll("_", " ")} · Opened {date(item.openedAt)}
                {item.assignedTo ? ` · Assigned to ${item.assignedTo}` : ""}
              </small>
              {typeof item.details.errorMessage === "string" && (
                <small>{item.details.errorMessage}</small>
              )}
            </span>
            <em className={`incident-status ${item.status}`}>
              {item.status.toUpperCase()}
            </em>
            <div className="incident-actions">
              {canReview && item.status === "open" && (
                <button
                  disabled={saving === item.id}
                  onClick={() => update(item, { status: "acknowledged" })}
                >
                  Acknowledge
                </button>
              )}
              {canReview && item.status === "acknowledged" && (
                <>
                  <button
                    disabled={saving === item.id}
                    onClick={() => update(item, { status: "resolved" })}
                  >
                    Resolve
                  </button>
                  <button
                    disabled={saving === item.id}
                    onClick={() => update(item, { status: "open" })}
                  >
                    Reopen
                  </button>
                </>
              )}
              {canReview && item.status === "resolved" && (
                <button
                  disabled={saving === item.id}
                  onClick={() => update(item, { status: "open" })}
                >
                  Reopen
                </button>
              )}
              {canReview && !item.assignedTo && item.status !== "resolved" && (
                <button
                  disabled={saving === item.id}
                  onClick={() => update(item, { assignedTo: "local-operator" })}
                >
                  Assign to me
                </button>
              )}
              {canReview && item.assignedTo && (
                <button
                  disabled={saving === item.id}
                  onClick={() => update(item, { clearAssignment: true })}
                >
                  Unassign
                </button>
              )}
            </div>
          </article>
        ))
      )}
    </div>
  );
}
