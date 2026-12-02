import { NextRequest, NextResponse } from "next/server";
import { forwardAuth } from "../proxy";

export const dynamic = "force-dynamic";
export async function GET(request: NextRequest) {
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  const query = new URLSearchParams();
  for (const key of ["sourceId", "bbox", "zoom", "mode"]) {
    const value = request.nextUrl.searchParams.get(key);
    if (value) query.set(key, value);
  }
  try {
    const response = await fetch(new URL(`/v1/geography?${query}`, base), {
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(9_000),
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
