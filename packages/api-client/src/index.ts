import createClient from "openapi-fetch";
import type { paths } from "./schema";

export type { components, operations, paths } from "./schema";

export function createPermitSignalClient(baseUrl: string) {
  return createClient<paths>({
    baseUrl,
    fetch: (request: Request) => fetch(request, { credentials: "include" }),
  });
}
