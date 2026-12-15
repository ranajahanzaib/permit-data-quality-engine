import { collectDefaultMetrics, register } from "@prometheus-io/client";

export const dynamic = "force-dynamic";

if (!register.getSingleMetric("process_cpu_user_seconds_total")) {
  collectDefaultMetrics({ register });
}

export async function GET() {
  return new Response(await register.metrics(), {
    headers: { "Content-Type": register.contentType, "Cache-Control": "no-store" },
  });
}
