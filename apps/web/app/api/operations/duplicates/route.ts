import { NextRequest, NextResponse } from "next/server";
import { forwardAuth } from "../proxy";

export const dynamic = "force-dynamic";
const base = () => process.env.API_URL || "http://127.0.0.1:18180";

export async function GET(request: NextRequest) {
  const query = new URLSearchParams();
  for (const key of ["status", "limit"]) {
    const value = request.nextUrl.searchParams.get(key);
    if (value) query.set(key, value);
  }
  try {
    const response = await fetch(new URL(`/v1/duplicates?${query}`, base()), {
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(10_000),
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

export async function POST(request: Request) {
  try {
    const response = await fetch(new URL("/v1/duplicates/discover", base()), {
      method: "POST",
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(35_000),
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
