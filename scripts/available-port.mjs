import { spawnSync } from "node:child_process";
import net from "node:net";

const start = Number(process.argv[2] ?? 3000);
const end = Number(process.argv[3] ?? 3200);
if (
  !Number.isInteger(start) ||
  !Number.isInteger(end) ||
  start < 1 ||
  end < start
) {
  console.error("usage: node available-port.mjs <start> <end>");
  process.exit(2);
}

for (let port = start; port <= end; port += 1) {
  const probe = spawnSync(
    "lsof",
    ["-nP", "-t", `-iTCP:${port}`, "-sTCP:LISTEN"],
    { encoding: "utf8" },
  );
  if (!probe.error && (probe.status === 0 || probe.status === 1)) {
    if (probe.stdout.trim()) continue;
    console.log(port);
    process.exit(0);
  }
  try {
    await new Promise((resolve, reject) => {
      const server = net.createServer();
      server.once("error", reject);
      server.listen(port, "0.0.0.0", () => server.close(resolve));
    });
    console.log(port);
    process.exit(0);
  } catch {
    // Try the next local port.
  }
}

console.error(`no available port in range ${start}-${end}`);
process.exit(1);
