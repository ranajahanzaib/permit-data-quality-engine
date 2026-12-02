import { NextRequest, NextResponse } from "next/server";

export const dynamic = "force-dynamic";

export async function POST(request: NextRequest) {
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const upstream = await fetch(new URL("/v1/auth/logout", base), {
      method: "POST",
      headers: {
        Cookie: request.headers.get("cookie") || "",
        ...(request.headers.get("origin")
          ? { Origin: request.headers.get("origin")! }
          : {}),
      },
      cache: "no-store",
      signal: AbortSignal.timeout(5_000),
    });
    const response = new NextResponse(null, {
      status: upstream.status,
      headers: { "Cache-Control": "no-store" },
    });
    const cookie = upstream.headers.get("set-cookie");
    if (cookie) response.headers.set("Set-Cookie", cookie);
    return response;
  } catch {
    return NextResponse.json(
      { error: "Authentication service unavailable" },
      { status: 503 },
    );
  }
}
