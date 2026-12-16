# PermitSignal API client

This package provides typed requests for the session-authenticated operational API. Its path and response types are generated from [the OpenAPI specification](../../docs/operational-api-openapi.yaml).

From this directory, run `pnpm install` and `pnpm generate` to refresh `src/schema.d.ts` after changing the specification.

```ts
import { createPermitSignalClient } from "@permitsignal/api-client";

const api = createPermitSignalClient("http://127.0.0.1:18180");
const { data, error } = await api.GET("/v1/runs/{runID}", {
  params: { path: { runID: "123e4567-e89b-12d3-a456-426614174000" } },
});
```
