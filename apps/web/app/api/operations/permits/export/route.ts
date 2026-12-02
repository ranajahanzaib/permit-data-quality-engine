import { NextRequest, NextResponse } from "next/server";
import { forwardAuth } from "../../proxy";

export const dynamic = "force-dynamic";
export const maxDuration = 130;

export async function GET(request: NextRequest) {
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  const query = new URLSearchParams();
  const search = request.nextUrl.searchParams.get("q");
  if (search) query.set("q", search);
  try {
    const response = await fetch(
      new URL(`/v1/permits/export.csv?${query}`, base),
      {
        headers: forwardAuth(request),
        cache: "no-store",
        signal: AbortSignal.timeout(125_000),
      },
    );
    if (!response.ok) {
      const body = await response
        .json()
        .catch(() => ({ error: "Permit export failed" }));
      return NextResponse.json(body, {
        status: response.status,
        headers: { "Cache-Control": "no-store" },
      });
    }
    const headers = new Headers({
      "Cache-Control": "no-store",
      "Content-Type":
        response.headers.get("Content-Type") || "text/csv; charset=utf-8",
      "Content-Disposition":
        response.headers.get("Content-Disposition") ||
        'attachment; filename="permitsignal-permit-summaries.csv"',
    });
    const recordCount = response.headers.get("X-Export-Record-Count");
    if (recordCount) headers.set("X-Export-Record-Count", recordCount);
    return new NextResponse(response.body, {
      status: response.status,
      headers,
    });
  } catch {
    return NextResponse.json(
      { error: "Operational API unavailable" },
      { status: 503 },
    );
  }
}
