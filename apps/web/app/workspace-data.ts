export async function workspace<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const response = await fetch("/api/workspaces/" + path, {
    method, headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body), cache: "no-store",
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || "Workspace operation failed");
  return data as T;
}

export const canonicalFields = [
  "permit_number", "parent_permit_number", "original_permit_type", "permit_category",
  "original_status", "standardized_status", "work_description", "building_use",
  "construction_activity", "application_date", "issuance_date", "expiration_date",
  "completion_date", "source_modified_at", "original_address", "normalized_address",
  "street_number", "street_name", "unit", "municipality", "administrative_region",
  "postal_code", "country", "parcel_identifier", "latitude", "longitude",
  "declared_valuation", "currency", "permit_fee", "valuation_type",
];
export const operators = ["copy", "trim", "normalize_whitespace", "uppercase", "date_only", "decimal_string", "currency_usd", "currency_cad"];
export type Mapping = { version: string; fields: Array<{ source: string; target: string; operator: string }> };
export type RegistrySource = {
  id: string; municipality: string; provider: string; datasetId: string; endpoint: string;
  metadataEndpoint: string; identityField: string; enabled: boolean; requestsPerSecond?: number;
  csvResourceUrl?: string; csvIdentityField?: string; mapping?: Mapping;
};
export type RunStage = { stage: string; sequence: number; status: string; startedAt: string;
  finishedAt: string | null; durationMs: number | null; records: number; processed: number;
  quarantined: number; recordsPerSecond: number | null; errorClass: string | null; at?: string; message?: string };
export type Completeness = { sourceId: string; field: string; observedAt: string; populated: number; total: number; ratio: number | null };
export type Trend = { day: string; runs: number; succeeded: number; partial: number; failed: number; recordsQuarantined: number };
export type Finding = { sourceId: string; sourceRecordId: string; permitNumber: string | null;
  violation: { rule_id: string; severity: string; explanation: string } };
export type PermitDetail = { sourceId: string; sourceRecordId: string; record: { fields: Record<string, unknown> }; confidence: { score: number } };
export type PermitVersion = { id: number; observedAt: string; fields: Record<string, unknown>; contentFingerprint: string };

export function previewRequest(fields: Record<string, unknown>, overrides: unknown[], weights: Record<string, number>) {
  return {
    source_id: "workspace-preview", municipality_id: "preview", source_record_id: "sample",
    raw_record: fields,
    mapping: { version: "preview", fields: Object.keys(fields).filter(k => canonicalFields.includes(k)).map(k => ({ source: k, target: k, operator: "copy" })) },
    validation_policy: { version: "preview", overrides },
    confidence_profile: { version: "preview", weights, required_completeness_fields: ["permit_number", "application_date", "issuance_date", "original_address", "permit_category"] },
  };
}
