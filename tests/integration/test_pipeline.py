import json
from pathlib import Path
import subprocess
import time
import unittest

from permitsignal_analytics.publisher import publish
from permitsignal_analytics.query_service import query
from harness import CHICAGO, Fixture, ROOT, stop


class PipelineIntegration(unittest.TestCase):
    def test_resolution_schema_approval_and_distribution_rules(self):
        from http.cookiejar import CookieJar
        from urllib.request import HTTPCookieProcessor, Request, build_opener
        from harness import API, free_port, wait_http

        with Fixture() as fixture:
            fixture.rows["chicago"][1]["permit_"] = "P-10001"
            fixture.rows["chicago"][0]["permit_"] = "P-10001"
            fixture.ingest()
            subprocess.run(["go", "build", "-o", str(fixture.tmp / "api"), "."], cwd=API, env=fixture.env, check=True)
            port = free_port()
            base = f"http://127.0.0.1:{port}"
            password = "integration-test-password"
            env = {**fixture.env, "API_BIND": f"127.0.0.1:{port}", "PERMITSIGNAL_ALLOWED_ORIGINS": base,
                   **{f"PERMITSIGNAL_{role}_PASSWORD": password for role in
                      ("ADMIN", "DATA_ENGINEER", "QUALITY_REVIEWER", "ANALYST")}}
            api = subprocess.Popen([str(fixture.tmp / "api")], env=env, stdout=subprocess.DEVNULL)
            try:
                wait_http(base + "/healthz", api)
                opener = build_opener(HTTPCookieProcessor(CookieJar()))
                def request(path, method="GET", data=None):
                    payload = json.dumps(data if data is not None else {}).encode() if method != "GET" else None
                    req = Request(base + path, data=payload, method=method,
                                  headers={"Content-Type": "application/json", "Origin": base})
                    with opener.open(req, timeout=30) as response:
                        return json.load(response)
                request("/v1/auth/login", "POST", {"username": "admin", "password": password})
                result = request("/v1/duplicates/discover", "POST")
                self.assertEqual(result["rowsAffected"], 1)
                review = request("/v1/duplicates")["items"][0]
                self.assertEqual(review["algorithmVersion"], "probabilistic-1.0.0")
                request(f'/v1/duplicates/{review["id"]}', "PATCH", {"status": "confirmed_duplicate"})
                merge = request(f'/v1/duplicates/{review["id"]}/merge', "POST",
                                {"winner": "left", "fieldSources": {"issuance_date": "other"}})
                self.assertEqual(fixture.query("SELECT count(*) FROM public_permits")[0][0], 1)
                self.assertEqual(fixture.query("SELECT record #>> '{fields,issuance_date}' FROM public_permits")[0][0], "2025-01-02")
                request(f'/v1/merges/{merge["id"]}/reverse', "POST")
                self.assertEqual(fixture.query("SELECT count(*) FROM public_permits")[0][0], 2)
                self.assertIsNotNone(request("/v1/merges")["items"][0]["reversedAt"])

                fixture.drop_permit_column = True
                self.assertNotEqual(fixture.ingest(check=False).returncode, 0)
                review = request("/v1/schema-reviews?source=" + CHICAGO)["items"][0]
                self.assertEqual(review["state"], "pending")
                approved = request(f'/v1/schema-reviews/{CHICAGO}/{review["schemaHash"]}/approve', "POST", {"approve": True})
                job = request(f'/v1/runs/{approved["runId"]}/replay', "POST", {"maxPages": 100})
                worker = subprocess.Popen([str(fixture.tmp / "ingestion"), "worker", "--registry", str(fixture.registry)],
                                          env=fixture.env, stdout=subprocess.DEVNULL)
                try:
                    for _ in range(300):
                        state = fixture.query("SELECT state FROM ingestion_jobs WHERE id=%s", (job["id"],))[0][0]
                        if state in ("succeeded", "failed", "cancelled"):
                            break
                        time.sleep(0.1)
                    self.assertEqual(state, "succeeded")
                finally:
                    stop(worker)
                self.assertEqual(request("/v1/schema-reviews?source=" + CHICAGO)["items"][0]["state"], "replayed")
                self.assertEqual(fixture.query("SELECT count(*) FROM incidents WHERE kind='schema_review' AND status='open'")[0][0], 0)

                # A source created through the API uses its stored mapping in the worker.
                fixture.drop_permit_column = False
                provider = json.loads(fixture.registry.read_text())["sources"][0]
                config = {"id": "custom-city", "municipality": "Custom City", "provider": "Socrata",
                          "datasetId": "custom", "endpoint": provider["endpoint"],
                          "metadataEndpoint": provider["metadataEndpoint"], "identityField": "id",
                          "mapping": {"version": "1", "fields": [
                              {"source": "permit_", "target": "permit_number", "operator": "trim"},
                              {"source": "issue_date", "target": "work_description", "operator": "copy"}]}}
                self.assertTrue(request("/v1/sources", "POST", config)["enabled"])
                request("/v1/sources/custom-city", "PATCH", {"enabled": False})
                self.assertFalse(request("/v1/sources/custom-city")["enabled"])
                request("/v1/sources/custom-city", "PATCH", {"enabled": True})
                job = request("/v1/sources/custom-city/sync", "POST", {"maxPages": 2, "pageSize": 100})
                worker = subprocess.Popen([str(fixture.tmp / "ingestion"), "worker", "--registry", str(fixture.registry)],
                                          env=fixture.env, stdout=subprocess.DEVNULL)
                try:
                    for _ in range(300):
                        state = fixture.query("SELECT state FROM ingestion_jobs WHERE id=%s", (job["id"],))[0][0]
                        if state in ("succeeded", "failed", "cancelled"):
                            break
                        time.sleep(0.1)
                    self.assertEqual(state, "succeeded")
                finally:
                    stop(worker)
                fields = fixture.query("SELECT record->'fields' FROM canonical_permits WHERE source_id='custom-city' AND source_record_id='1'")[0][0]
                self.assertEqual(fields["work_description"], "2025-01-01")
                preview = request("/v1/quality/preview", "POST", {
                    "source_id": "preview", "municipality_id": "preview", "source_record_id": "sample",
                    "raw_record": {"permit_number": "P-1", "issuance_date": "2024-01-01", "application_date": "2025-01-01"},
                    "mapping": {"version": "1", "fields": [
                        {"source": name, "target": name, "operator": "copy"}
                        for name in ("permit_number", "issuance_date", "application_date")]}})
                self.assertIn("date.issue_before_application", [v["rule_id"] for v in preview["violations"]])
                self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permits WHERE source_id='preview'")[0][0], 0)
                self.assertTrue(request("/v1/quality/completeness?latest=true")["items"])
            finally:
                stop(api)

            # Comparable run distributions use immutable observations and explicit sample limits.
            fixture.execute("UPDATE distribution_policies SET min_samples=2 WHERE singleton")
            for category in ("residential", "commercial"):
                run = fixture.query("""INSERT INTO ingestion_runs(id,source_id,mode,state,pages_fetched)
                  VALUES(gen_random_uuid(),%s,'snapshot','running',1) RETURNING id""", (CHICAGO,))[0][0]
                fixture.execute("""UPDATE canonical_permits SET last_run_id=%s,
                  record=jsonb_set(record,'{fields,permit_category}',to_jsonb(%s::text),true)
                  WHERE source_id=%s""", (run, category, CHICAGO))
                fixture.execute("UPDATE ingestion_runs SET state='succeeded',finished_at=now() WHERE id=%s", (run,))
            self.assertGreater(fixture.query("SELECT count(*) FROM distribution_violations WHERE field='permit_category'")[0][0], 0)
            self.assertGreater(fixture.query("SELECT count(*) FROM incidents WHERE kind='distribution_anomaly'")[0][0], 0)

    def test_privacy_redaction_retention_and_source_erasure(self):
        from permitsignal_analytics.privacy import purge

        with Fixture() as fixture:
            fixture.ingest(CHICAGO)
            fixture.ingest("seattle-building-permits")
            output = fixture.tmp / "snapshots"
            snapshot = publish(fixture.dsn, output)
            fixture.execute("UPDATE privacy_policy SET redacted_fields=ARRAY['permit_number','source_record_id'] WHERE singleton")
            revision = fixture.query("SELECT revision FROM privacy_policy")[0][0]
            self.assertEqual(fixture.query("SELECT count(*) FROM public_permit_search WHERE search_text LIKE '%p-1%'")[0][0], 0)
            rows = fixture.query("SELECT source_record_id,permit_number,record FROM public_permits WHERE source_id=%s", (CHICAGO,))
            self.assertEqual(len(rows), 2)
            self.assertTrue(all(row[0].startswith("redacted-") and row[1] is None and
                                row[2]["source_record_id"] == row[0] and
                                "permit_number" not in row[2]["fields"] for row in rows))
            with self.assertRaises(FileNotFoundError):
                query(output, "canonical_permits", snapshot.name, None, 10, 0, revision)
            self.assertEqual(purge(fixture.dsn, output), [snapshot.name])
            purge(fixture.dsn, output, apply=True)
            self.assertFalse(snapshot.exists())

            def maintenance(action, source, *args):
                return json.loads(fixture.command("privacy", "--action", action, "--source", source, *args).stdout)

            maintenance("policy", CHICAGO, "--days", "30", "--apply")
            fixture.execute("UPDATE canonical_permits SET last_seen_at=now()-interval '31 days' WHERE source_id=%s AND source_record_id='1'", (CHICAGO,))
            self.assertEqual(maintenance("prune", CHICAGO)["records"], 1)
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permit_versions WHERE source_id=%s AND source_record_id='1'", (CHICAGO,))[0][0], 1)
            self.assertEqual(maintenance("prune", CHICAGO, "--apply")["records"], 1)
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permit_versions WHERE source_id=%s AND source_record_id='1'", (CHICAGO,))[0][0], 0)
            self.assertEqual(maintenance("erase", CHICAGO)["records"], 1)
            maintenance("erase", CHICAGO, "--apply")
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permits WHERE source_id=%s", (CHICAGO,))[0][0], 0)
            self.assertEqual(fixture.query("SELECT count(*) FROM raw_artifacts WHERE source_id=%s AND deleted_at IS NULL", (CHICAGO,))[0][0], 0)
            self.assertIsNotNone(fixture.query("SELECT completed_at FROM privacy_source_deletions WHERE source_id=%s", (CHICAGO,))[0][0])
            self.assertNotEqual(fixture.ingest(CHICAGO, check=False).returncode, 0)
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permits WHERE source_id='seattle-building-permits'")[0][0], 1)
            maintenance("erase", CHICAGO, "--apply")

    def test_ingestion_history_recovery_replay_and_publication(self):
        with Fixture() as fixture:
            first = fixture.ingest()
            self.assertEqual(first["state"], "succeeded")
            self.assertEqual(first["recordsProcessed"], 2)
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permits")[0][0], 2)

            repeated = fixture.ingest()
            self.assertEqual(repeated["recordsProcessed"], 2)
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permit_versions")[0][0], 2)

            # A late change is recorded once, even when its source date is older.
            fixture.rows["chicago"][0].update(permit_="P-1-UPDATED", issue_date="2020-01-01")
            fixture.extra_column = True
            fixture.rows["chicago"].append({"permit_": "missing identity"})
            changed = fixture.ingest()
            self.assertEqual(changed["recordsQuarantined"], 1)
            self.assertEqual(fixture.query("SELECT count(*) FROM ingestion_dead_letter_records")[0][0], 1)
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permit_versions")[0][0], 3)
            self.assertEqual(fixture.query("SELECT count(*) FROM schema_snapshots")[0][0], 2)

            # A missing source row is not evidence of deletion.
            fixture.rows["chicago"] = fixture.rows["chicago"][:1]
            fixture.ingest()
            self.assertEqual(fixture.query("SELECT count(*) FROM canonical_permits")[0][0], 2)

            # A failed checkpoint write must roll back the page's canonical writes.
            checkpoint = fixture.query("SELECT cursor,last_run_id FROM source_mode_checkpoints WHERE source_id=%s", (CHICAGO,))
            fixture.execute("""CREATE FUNCTION fail_checkpoint() RETURNS trigger LANGUAGE plpgsql AS $$
              BEGIN RAISE EXCEPTION 'injected checkpoint failure'; END $$;
              CREATE TRIGGER fail_checkpoint BEFORE INSERT OR UPDATE ON source_mode_checkpoints
              FOR EACH ROW EXECUTE FUNCTION fail_checkpoint();""")
            fixture.rows["chicago"][0]["permit_"] = "SHOULD-ROLL-BACK"
            failure = fixture.ingest(check=False)
            self.assertNotEqual(failure.returncode, 0)
            self.assertEqual(fixture.query("SELECT cursor,last_run_id FROM source_mode_checkpoints WHERE source_id=%s", (CHICAGO,)), checkpoint)
            self.assertEqual(fixture.query("SELECT permit_number FROM canonical_permits WHERE source_id=%s AND source_record_id='1'", (CHICAGO,))[0][0], "P-1-UPDATED")
            fixture.execute("DROP TRIGGER fail_checkpoint ON source_mode_checkpoints; DROP FUNCTION fail_checkpoint()")

            # An expired worker lease is recovered and the stored raw page is replayed.
            options = json.dumps({"maxPages": 2, "pageSize": 100, "replayRunId": first["runId"]})
            job = fixture.query("""INSERT INTO ingestion_jobs(source_id,state,lease_owner,lease_until,attempts,options)
              VALUES(%s,'running','stopped-worker',now()-interval '1 minute',1,%s) RETURNING id""", (CHICAGO, options))[0][0]
            worker = subprocess.Popen([str(fixture.tmp / "ingestion"), "worker", "--registry", str(fixture.registry)],
                                      env=fixture.env, stdout=subprocess.DEVNULL)
            try:
                for _ in range(300):
                    state, attempts = fixture.query("SELECT state,attempts FROM ingestion_jobs WHERE id=%s", (job,))[0]
                    if state in ("succeeded", "failed", "cancelled"):
                        break
                    time.sleep(0.1)
                self.assertEqual(state, "succeeded", fixture.query("SELECT error_message FROM ingestion_jobs WHERE id=%s", (job,)))
                self.assertEqual(attempts, 2)
            finally:
                stop(worker)
            self.assertEqual(fixture.query("SELECT count(*) FROM ingestion_runs WHERE replay_of_run_id=%s AND state='succeeded'", (first["runId"],))[0][0], 1)
            self.assertEqual(fixture.query("SELECT cursor,last_run_id FROM source_mode_checkpoints WHERE source_id=%s", (CHICAGO,)), checkpoint)
            self.assertEqual(fixture.query("SELECT permit_number FROM canonical_permits WHERE source_id=%s AND source_record_id='1'", (CHICAGO,))[0][0], "P-1")

            # Removing a mapped field preserves the new schema and records the missing value.
            fixture.drop_permit_column = True
            del fixture.rows["chicago"][0]["permit_"]
            blocked = fixture.ingest(check=False)
            self.assertNotEqual(blocked.returncode, 0)
            self.assertEqual(fixture.query("SELECT count(*) FROM schema_snapshots")[0][0], 3)
            self.assertEqual(fixture.query("SELECT permit_number FROM canonical_permits WHERE source_id=%s AND source_record_id='1'", (CHICAGO,))[0][0], "P-1")
            self.assertEqual(fixture.query("SELECT count(*) FROM source_schema_reviews WHERE state='pending'")[0][0], 1)
            self.assertEqual(fixture.query("SELECT count(*) FROM incidents WHERE kind='schema_review' AND status='open'")[0][0], 1)

            profile = json.loads((ROOT / "configs/confidence-profiles/default.v1.json").read_text())
            profile["version"] = "1.1.0"
            profile_path = fixture.tmp / "profile.json"
            profile_path.write_text(json.dumps(profile))
            fixture.command("rescore", "--profile", str(profile_path), CHICAGO)
            self.assertGreater(fixture.query("SELECT count(*) FROM record_confidence_snapshots WHERE methodology_version='1.1.0'")[0][0], 0)

            output = fixture.tmp / "snapshots"
            snapshot = publish(fixture.dsn, output)
            manifest = json.loads((snapshot / "manifest.json").read_text())
            self.assertEqual(manifest["recordCount"], 2)
            rows = query(output, "canonical_permits", snapshot.name, CHICAGO, 100, 0)
            self.assertEqual(len(rows["items"]), 2)
            self.assertTrue(all((snapshot / item["path"]).is_file() for item in manifest["artifacts"]))
            second = publish(fixture.dsn, output)
            self.assertNotEqual(snapshot, second)
            self.assertEqual(len(query(output, "canonical_permits", snapshot.name, CHICAGO, 100, 0)["items"]), 2)


if __name__ == "__main__":
    unittest.main(verbosity=2)
