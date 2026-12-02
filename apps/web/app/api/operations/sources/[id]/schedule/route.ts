import { NextResponse } from "next/server";
import { forwardAuth } from "../../../proxy";

export const dynamic = "force-dynamic";
export async function GET(
  request: Request,
  context: { params: Promise<{ id: string }> },
) {
  const { id } = await context.params;
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const response = await fetch(
      new URL(`/v1/sources/${encodeURIComponent(id)}/schedule`, base),
      {
        headers: forwardAuth(request),
        cache: "no-store",
        signal: AbortSignal.timeout(5_000),
      },
    );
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
export async function PUT(
  request: Request,
  context: { params: Promise<{ id: string }> },
) {
  const { id } = await context.params;
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const response = await fetch(
      new URL(`/v1/sources/${encodeURIComponent(id)}/schedule`, base),
      {
        method: "PUT",
        headers: forwardAuth(request, { "Content-Type": "application/json" }),
        body: await request.text(),
        cache: "no-store",
        signal: AbortSignal.timeout(5_000),
      },
    );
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
