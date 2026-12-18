import { NextResponse } from "next/server";
import { forwardAuth } from "../../operations/proxy";

export const dynamic = "force-dynamic";
function allowed(path: string[]) {
  const source = /^[a-z0-9][a-z0-9-]{0,127}$/;
  if (path[0] === "sources") return path.length === 1 || (path.length === 2 && source.test(path[1]));
  if (path[0] === "runs") return /^[a-f0-9-]{36}$/.test(path[1] || "") &&
    (path.length === 2 || (path.length === 3 && ["stages", "logs"].includes(path[2])));
  if (path[0] === "permits") return source.test(path[1] || "") && !!path[2] && path[2].length <= 256 &&
    !/[\u0000-\u001f]/.test(path[2]) && (path.length === 3 || (path.length === 4 && ["versions", "confidence"].includes(path[3])));
  return path.length === 2 && path[0] === "quality" && ["completeness", "trends", "violations", "preview"].includes(path[1]);
}
async function proxy(request: Request, context: { params: Promise<{ path: string[] }> }) {
  const { path } = await context.params;
  const route = path.join("/");
  if (!allowed(path) || path.some(p => p === "." || p === ".."))
    return NextResponse.json({ error: "Unknown workspace operation" }, { status: 404 });
  const method = request.method;
  if (!(method === "GET" || (method === "POST" && (route === "sources" || route === "quality/preview")) ||
    (method === "PATCH" && /^sources\/[a-z0-9-]+$/.test(route))))
    return NextResponse.json({ error: "Method not allowed" }, { status: 405 });
  const query = new URL(request.url).searchParams;
  const base = process.env.API_URL || "http://127.0.0.1:18180";
  try {
    const body = method === "GET" ? undefined : await request.text();
    if (body && body.length > 65536) return NextResponse.json({ error: "Request too large" }, { status: 413 });
    const result = await fetch(new URL(`/v1/${path.map(encodeURIComponent).join("/")}?${query}`, base), {
      method, headers: forwardAuth(request, { "Content-Type": "application/json" }),
      body, cache: "no-store", signal: AbortSignal.timeout(15000),
    });
    return NextResponse.json(await result.json(), { status: result.status, headers: { "Cache-Control": "no-store" } });
  } catch { return NextResponse.json({ error: "Operational API unavailable" }, { status: 503 }); }
}
export const GET = proxy;
export const POST = proxy;
export const PATCH = proxy;
