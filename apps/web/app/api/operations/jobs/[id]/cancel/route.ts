import { NextResponse } from "next/server";
import { forwardAuth } from "../../../proxy";

export const dynamic = "force-dynamic";
export async function POST(
  request: Request,
  context: { params: Promise<{ id: string }> },
) {
  const { id } = await context.params;
  if (!/^\d+$/.test(id))
    return NextResponse.json(
      { error: "Invalid job identifier" },
      { status: 400 },
    );
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const response = await fetch(new URL(`/v1/jobs/${id}/cancel`, base), {
      method: "POST",
      headers: forwardAuth(request),
      cache: "no-store",
      signal: AbortSignal.timeout(5_000),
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
