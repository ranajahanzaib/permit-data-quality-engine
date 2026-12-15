import { NextResponse } from "next/server";
import { forwardAuth } from "../../../../../proxy";

export const dynamic = "force-dynamic";
export async function GET(request: Request, context: { params: Promise<{ snapshotID: string; report: string; format: string }> }) {
  const { snapshotID, report, format } = await context.params;
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  const path = [snapshotID, report, format].map(encodeURIComponent).join("/");
  try {
    const response = await fetch(new URL("/v1/reports/snapshots/" + path, base), {
      headers: forwardAuth(request), cache: "no-store", signal: AbortSignal.timeout(30000),
    });
    if (!response.ok) return NextResponse.json({ error: "Report unavailable" }, { status: response.status });
    const headers = new Headers({ "Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff" });
    for (const key of ["Content-Type", "Content-Disposition"]) {
      const value = response.headers.get(key);
      if (value) headers.set(key, value);
    }
    return new Response(response.body, { status: response.status, headers });
  } catch {
    return NextResponse.json({ error: "Report unavailable" }, { status: 503 });
  }
}
