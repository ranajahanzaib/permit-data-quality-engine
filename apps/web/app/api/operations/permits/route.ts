import { NextRequest, NextResponse } from "next/server";
import { forwardAuth } from "../proxy";

export const dynamic = "force-dynamic";
export async function GET(request: NextRequest) {
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  const query = new URLSearchParams();
  for (const key of ["limit", "cursor", "q"]) {
    const value = request.nextUrl.searchParams.get(key);
    if (value) query.set(key, value);
  }
  try {
    const response = await fetch(new URL(`/v1/permits?${query}`, base), {
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(5_000),
    });
    const body = await response.json();
    return NextResponse.json(body, {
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
