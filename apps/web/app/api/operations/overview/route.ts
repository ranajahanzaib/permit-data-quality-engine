import { NextResponse } from "next/server";
import { forwardAuth } from "../proxy";

export const dynamic = "force-dynamic";

export async function GET(request: Request) {
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const response = await fetch(new URL("/v1/overview", base), {
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(5_000),
    });
    if (!response.ok)
      return NextResponse.json(
        { error: "Operational API unavailable" },
        { status: 503 },
      );
    return NextResponse.json(await response.json(), {
      headers: { "Cache-Control": "no-store" },
    });
  } catch {
    return NextResponse.json(
      { error: "Operational API unavailable" },
      { status: 503 },
    );
  }
}
