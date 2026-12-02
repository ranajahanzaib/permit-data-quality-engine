import { NextResponse } from "next/server";
import { forwardAuth } from "../proxy";

export const dynamic = "force-dynamic";
export async function GET(request: Request) {
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const response = await fetch(new URL("/v1/quality/summary", base), {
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
