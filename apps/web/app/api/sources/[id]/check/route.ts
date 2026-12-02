import { NextResponse } from "next/server";
import { readFile } from "node:fs/promises";
import path from "node:path";

export const dynamic = "force-dynamic";
export const maxDuration = 45;

type Source = {
  id: string;
  provider: string;
  datasetId: string;
  endpoint: string;
  metadataEndpoint: string;
};
const json = (data: unknown, status = 200) =>
  NextResponse.json(data, { status, headers: { "Cache-Control": "no-store" } });

async function readJson(url: string) {
  const response = await fetch(url, {
    signal: AbortSignal.timeout(20_000),
    headers: {
      Accept: "application/json",
      "User-Agent": "PermitSignal/0.1 source metadata checker",
    },
    cache: "no-store",
    redirect: "error",
  });
  if (!response.ok)
    throw new Error(`Upstream returned HTTP ${response.status}`);
  const declaredSize = Number(response.headers.get("content-length") || 0);
  if (declaredSize > 2_000_000)
    throw new Error("Provider metadata exceeded the 2 MB response limit");
  if (!response.body) throw new Error("Provider returned an empty response");
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > 2_000_000) {
      await reader.cancel();
      throw new Error("Provider metadata exceeded the 2 MB response limit");
    }
    chunks.push(value);
  }
  const bytes = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) {
    bytes.set(chunk, offset);
    offset += chunk.byteLength;
  }
  let value: unknown;
  try {
    value = JSON.parse(new TextDecoder().decode(bytes));
  } catch {
    throw new Error("Provider response was not valid JSON");
  }
  if (!value || typeof value !== "object")
    throw new Error("Upstream response was not a JSON object");
  return value as Record<string, any>;
}

export async function POST(
  _request: Request,
  context: { params: Promise<{ id: string }> },
) {
  const { id } = await context.params;
  const projectRoot =
    process.env.PERMITSIGNAL_ROOT ?? path.resolve(process.cwd(), "../..");
  const registryPath = path.join(projectRoot, "configs/sources/registry.json");
  const registry = JSON.parse(await readFile(registryPath, "utf8")) as {
    sources: Source[];
  };
  const source = registry.sources.find((item) => item.id === id);
  if (!source) return json({ error: "Unknown source" }, 404);
  const started = Date.now();
  try {
    let rows: number | null = null;
    let fields: string[] = [];
    let providerUpdatedAt: string | null = null;
    let capabilities: string[] = [];

    if (source.provider === "Socrata") {
      const meta = await readJson(source.metadataEndpoint);
      const columns = Array.isArray(meta.columns) ? meta.columns : [];
      fields = columns
        .map((c: any) => c.fieldName)
        .filter(
          (v: unknown): v is string =>
            typeof v === "string" && !v.startsWith(":"),
        );
      const countUrl = new URL(source.endpoint);
      countUrl.searchParams.set("$select", "count(*) as total");
      const count = await readJson(countUrl.toString());
      rows = Number(count[0]?.total);
      providerUpdatedAt = meta.rowsUpdatedAt
        ? new Date(Number(meta.rowsUpdatedAt) * 1000).toISOString()
        : null;
      capabilities = [
        "metadata discovery",
        "SoQL count query",
        "field discovery",
      ];
    } else if (source.provider === "ArcGIS REST") {
      const meta = await readJson(source.metadataEndpoint);
      fields = (meta.fields ?? [])
        .map((f: any) => f.name)
        .filter((v: unknown): v is string => typeof v === "string");
      const countUrl = new URL(source.endpoint);
      countUrl.searchParams.set("where", "1=1");
      countUrl.searchParams.set("returnCountOnly", "true");
      countUrl.searchParams.set("f", "json");
      const count = await readJson(countUrl.toString());
      rows = Number(count.count);
      providerUpdatedAt = meta.editingInfo?.dataLastEditDate
        ? new Date(meta.editingInfo.dataLastEditDate).toISOString()
        : null;
      capabilities = [
        "layer metadata",
        "object identity discovery",
        "count query",
        ...(meta.advancedQueryCapabilities?.supportsPagination
          ? ["offset pagination advertised"]
          : []),
      ];
    } else if (source.provider === "CARTO") {
      const metaUrl = new URL(source.endpoint);
      metaUrl.searchParams.set("q", "SELECT * FROM permits LIMIT 0");
      metaUrl.searchParams.set("format", "JSON");
      const schema = await readJson(metaUrl.toString());
      fields = Array.isArray(schema.fields)
        ? schema.fields
            .map((f: any) => f.name)
            .filter((v: unknown): v is string => typeof v === "string")
        : Object.keys(schema.fields ?? {});
      const countUrl = new URL(source.endpoint);
      countUrl.searchParams.set("q", "SELECT count(*) AS total FROM permits");
      countUrl.searchParams.set("format", "JSON");
      const count = await readJson(countUrl.toString());
      rows = Number(count.rows?.[0]?.total);
      capabilities = ["read-only SQL API", "schema discovery", "count query"];
    } else if (source.provider === "CKAN") {
      const pkg = await readJson(source.metadataEndpoint);
      if (!pkg.success || !pkg.result)
        throw new Error("CKAN package discovery failed");
      const resource = (pkg.result.resources ?? []).find(
        (r: any) => r.datastore_active === true,
      );
      if (!resource)
        throw new Error(
          "Dataset is reachable but no DataStore resource is enabled",
        );
      const base = source.endpoint.replace(/\/$/, "");
      const resultUrl = new URL(`${base}/datastore_search`);
      resultUrl.searchParams.set("resource_id", resource.id);
      resultUrl.searchParams.set("limit", "1");
      const result = await readJson(resultUrl.toString());
      if (!result.success || !result.result)
        throw new Error("CKAN DataStore query failed");
      rows = Number(result.result.total);
      fields = (result.result.fields ?? [])
        .map((f: any) => f.id)
        .filter((v: unknown): v is string => typeof v === "string");
      capabilities = [
        "package discovery",
        "resource discovery",
        "DataStore query",
      ];
    }
    if (!Number.isFinite(rows) || !fields.length)
      throw new Error(
        "Provider responded, but a usable count or schema was not returned",
      );
    return json({
      sourceId: id,
      provider: source.provider,
      status: "reachable",
      observedAt: new Date().toISOString(),
      latencyMs: Date.now() - started,
      rows,
      fields,
      fieldCount: fields.length,
      providerUpdatedAt,
      capabilities,
    });
  } catch (error) {
    return json(
      {
        sourceId: id,
        provider: source.provider,
        status: "unavailable",
        observedAt: new Date().toISOString(),
        latencyMs: Date.now() - started,
        error: error instanceof Error ? error.message : "Source check failed",
      },
      502,
    );
  }
}
