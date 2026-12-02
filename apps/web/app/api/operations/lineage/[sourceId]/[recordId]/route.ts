import { NextResponse } from "next/server";
import { forwardAuth } from "../../../proxy";

export const dynamic = "force-dynamic";
export async function GET(
  request: Request,
  context: { params: Promise<{ sourceId: string; recordId: string }> },
) {
  const { sourceId, recordId } = await context.params;
  if (!sourceId || sourceId.length > 128 || !recordId || recordId.length > 256)
    return NextResponse.json(
      { error: "Invalid canonical record identifier" },
      { status: 400 },
    );
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const path = `/v1/lineage/${encodeURIComponent(sourceId)}/${encodeURIComponent(recordId)}`;
    const response = await fetch(new URL(path, base), {
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(7_000),
    });
    return NextResponse.json(await response.json(), {
      status: response.status,
      headers: { "Cache-Control": "no-store" },
    });
  } catch {
    return NextResponse.json(
      { error: "Operational API unavailable" },
      { status: 503 },
    );
  }
}
