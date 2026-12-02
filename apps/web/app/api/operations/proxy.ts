export function forwardAuth(request: Request, initial?: HeadersInit): Headers {
  const headers = new Headers(initial);
  const cookie = request.headers.get("cookie");
  const origin = request.headers.get("origin");
  if (cookie) headers.set("Cookie", cookie);
  if (origin) headers.set("Origin", origin);
  return headers;
}
