import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createServer } from "node:net";
import { createRequire } from "node:module";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../../", import.meta.url));
const require = createRequire(new URL("../../apps/web/package.json", import.meta.url));
const Ajv2020 = require("ajv/dist/2020").default;
const addFormats = require("ajv-formats").default;
const ajv = new Ajv2020({ allErrors: true, strict: true, allowUnionTypes: true });
addFormats(ajv);
const schema = JSON.parse(await readFile(new URL("../../packages/contracts/canonical-permit.v1.schema.json", import.meta.url)));
const validate = ajv.compile(schema);
let server, base;
before(async () => {
  const socket = createServer();
  await new Promise(resolve => socket.listen(0, "127.0.0.1", resolve));
  const port = socket.address().port;
  await new Promise(resolve => socket.close(resolve));
  base = `http://127.0.0.1:${port}`;
  server = spawn(`${root}engines/quality-engine/target/debug/quality-engine-server`, [], {
    env: { ...process.env, QUALITY_ENGINE_BIND: `127.0.0.1:${port}`, PERMITSIGNAL_ROOT: root },
    stdio: "inherit",
  });
  let spawnError;
  server.on("error", error => { spawnError = error; });
  for (let attempt = 0; attempt < 100; attempt++) {
    if (spawnError) throw spawnError;
    if (server.exitCode !== null) throw new Error("Quality engine exited before becoming ready");
    try { if ((await fetch(base + "/healthz")).ok) return; } catch {}
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  throw new Error("Quality engine did not become ready");
});
after(() => server?.kill());
async function processRecord(raw_record, source_id = "chicago-building-permits") {
  return fetch(base + "/v1/process", {
    method: "POST", headers: { "content-type": "application/json" },
    body: JSON.stringify({ source_id, municipality_id: "chicago", source_record_id: "1", raw_record }),
  });
}
test("processed records satisfy the canonical schema and retain lineage", async () => {
  const response = await processRecord({ permit_: " P-1 ", reported_cost: "123.45", extra: "retained" });
  assert.equal(response.status, 200);
  const { record, violations, confidence } = await response.json();
  assert.ok(validate(record), JSON.stringify(validate.errors));
  assert.equal(record.fields.permit_number, "P-1");
  assert.equal(record.fields.declared_valuation, "123.45");
  assert.equal(record.unmapped_fields.extra, "retained");
  assert.equal(record.field_lineage.permit_number.source_field, "permit_");
  assert.ok(Array.isArray(violations));
  assert.ok(confidence.score >= 0 && confidence.score <= 100);
});
test("fingerprints are stable and include changes to unmapped data", async () => {
  const a = await (await processRecord({ permit_: "P-1", extra: "a" })).json();
  const b = await (await processRecord({ extra: "a", permit_: "P-1" })).json();
  const c = await (await processRecord({ permit_: "P-1", extra: "b" })).json();
  assert.equal(a.record.content_fingerprint, b.record.content_fingerprint);
  assert.notEqual(a.record.content_fingerprint, c.record.content_fingerprint);
});
test("unknown mappings and invalid input are rejected", async () => {
  assert.equal((await processRecord({}, "unknown-source")).status, 422);
  const response = await fetch(base + "/v1/process", {
    method: "POST", headers: { "content-type": "application/json" }, body: "{}",
  });
  assert.equal(response.status, 422);
});
test("removed and retyped source fields are classified as breaking", async () => {
  const field = (name, data_type) => ({ name, data_type, nullable: true, required: false });
  const response = await fetch(base + "/v1/schema/diff", {
    method: "POST", headers: { "content-type": "application/json" },
    body: JSON.stringify({ old: [field("permit", "text"), field("date", "text")],
      new: [field("date", "number")] }),
  });
  assert.equal(response.status, 200);
  const result = await response.json();
  assert.equal(result.classification, "breaking");
  assert.deepEqual(result.changes.map(change => change.kind).sort(), ["removed", "type_changed"]);
});
