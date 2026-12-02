import { NextResponse } from "next/server";
import { forwardAuth } from "../../../proxy";

export const dynamic = "force-dynamic";
export async function POST(
  request: Request,
  context: { params: Promise<{ id: string }> },
) {
  const { id } = await context.params;
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  let body: unknown = {};
  try {
    body = await request.json();
  } catch {
    /* the API applies bounded defaults */
  }
  try {
    const response = await fetch(
      new URL(`/v1/sources/${encodeURIComponent(id)}/sync`, base),
      {
        method: "POST",
        headers: forwardAuth(request, { "Content-Type": "application/json" }),
        body: JSON.stringify(body),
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
