import { NextResponse } from "next/server";
import { readFile } from "node:fs/promises";
import path from "node:path";

export const dynamic = "force-dynamic";

export async function GET() {
  const projectRoot =
    process.env.PERMITSIGNAL_ROOT ?? path.resolve(process.cwd(), "../..");
  const registryPath = path.join(projectRoot, "configs/sources/registry.json");
  const registry = JSON.parse(await readFile(registryPath, "utf8"));
  return NextResponse.json(registry, {
    headers: { "Cache-Control": "no-store" },
  });
}
