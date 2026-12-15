-- Incident history and durable alert delivery.
ALTER TABLE incidents DROP CONSTRAINT IF EXISTS incidents_fingerprint_status_key;
WITH ranked AS (
  SELECT id,row_number() OVER (PARTITION BY fingerprint ORDER BY updated_at DESC,id DESC) AS n
  FROM incidents WHERE status IN ('open','acknowledged')
) UPDATE incidents SET status='resolved',resolved_at=now(),updated_at=now()
  WHERE id IN (SELECT id FROM ranked WHERE n>1);
CREATE UNIQUE INDEX IF NOT EXISTS incidents_active_fingerprint_idx ON incidents(fingerprint)
  WHERE status IN ('open','acknowledged');

CREATE TABLE IF NOT EXISTS incident_timeline (
  id bigserial PRIMARY KEY, incident_id bigint NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
  event_type text NOT NULL, details jsonb NOT NULL DEFAULT '{}'::jsonb, occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS incident_timeline_order_idx ON incident_timeline(incident_id,id);
CREATE OR REPLACE FUNCTION capture_incident_timeline() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP='INSERT' THEN
    INSERT INTO incident_timeline(incident_id,event_type,details) VALUES(NEW.id,'opened',jsonb_build_object('status',NEW.status,'actor',coalesce(nullif(current_setting('permitsignal.actor',true),''),'system')));
  ELSE
    IF OLD.status IS DISTINCT FROM NEW.status THEN
      INSERT INTO incident_timeline(incident_id,event_type,details)
        VALUES(NEW.id,'status_changed',jsonb_build_object('from',OLD.status,'to',NEW.status,'actor',coalesce(nullif(current_setting('permitsignal.actor',true),''),'system')));
    END IF;
    IF OLD.assigned_to IS DISTINCT FROM NEW.assigned_to THEN
      INSERT INTO incident_timeline(incident_id,event_type,details)
        VALUES(NEW.id,'assigned',jsonb_build_object('assignedTo',NEW.assigned_to,'actor',coalesce(nullif(current_setting('permitsignal.actor',true),''),'system')));
    END IF;
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS incident_timeline_capture ON incidents;
CREATE TRIGGER incident_timeline_capture AFTER INSERT OR UPDATE OF status,assigned_to ON incidents
  FOR EACH ROW EXECUTE FUNCTION capture_incident_timeline();
INSERT INTO incident_timeline(incident_id,event_type,details,occurred_at)
SELECT i.id,'baseline',jsonb_build_object('status',i.status),i.updated_at FROM incidents i
WHERE NOT EXISTS (SELECT 1 FROM incident_timeline t WHERE t.incident_id=i.id);

CREATE TABLE IF NOT EXISTS alert_policies (
  kind text PRIMARY KEY, enabled boolean NOT NULL DEFAULT true,
  threshold double precision NOT NULL CHECK (threshold>0),
  cooldown_seconds integer NOT NULL DEFAULT 3600 CHECK (cooldown_seconds BETWEEN 60 AND 2592000),
  channels text[] NOT NULL DEFAULT '{}', updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO alert_policies(kind,threshold) VALUES
 ('source_unavailable',3),('stale_source',48),('breaking_schema',1),('volume_change',50),
 ('completeness_degradation',15),('confidence_degradation',15),('worker_failure',1)
ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS incident_conditions (
  fingerprint text PRIMARY KEY, incident_id bigint REFERENCES incidents(id), active boolean NOT NULL DEFAULT false
);
CREATE TABLE IF NOT EXISTS incident_notification_state (
  incident_id bigint PRIMARY KEY REFERENCES incidents(id) ON DELETE CASCADE, last_enqueued_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS incident_notifications (
  id bigserial PRIMARY KEY, incident_id bigint NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
  channel text NOT NULL, payload jsonb NOT NULL, state text NOT NULL DEFAULT 'pending'
    CHECK (state IN ('pending','sending','sent','failed')),
  attempts integer NOT NULL DEFAULT 0, available_at timestamptz NOT NULL DEFAULT now(),
  lease_until timestamptz, sent_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS incident_notifications_due_idx ON incident_notifications(state,available_at);
CREATE INDEX IF NOT EXISTS ingestion_runs_alert_finished_idx ON ingestion_runs(source_id,finished_at DESC,id DESC)
  WHERE finished_at IS NOT NULL AND mode<>'raw_replay';

-- Normalize only metadata needed to compare fields. Unknown provider shapes remain unavailable.
CREATE OR REPLACE FUNCTION incident_schema_fields(provider text, raw jsonb) RETURNS jsonb LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE result jsonb := '{}'; item jsonb; k text; typ text; nullable jsonb;
BEGIN
  IF provider='Socrata' AND jsonb_typeof(raw->'columns')='array' THEN
    FOR item IN SELECT value FROM jsonb_array_elements(raw->'columns') LOOP
      k:=item->>'fieldName'; typ:=item->>'dataTypeName';
      IF k IS NOT NULL AND k<>'' THEN result:=result||jsonb_build_object(k,jsonb_build_array(typ,NULL)); END IF;
    END LOOP;
  ELSIF provider IN ('ArcGIS REST','CKAN') AND jsonb_typeof(raw->'fields')='array' THEN
    FOR item IN SELECT value FROM jsonb_array_elements(raw->'fields') LOOP
      k:=item->>'name'; typ:=item->>'type'; nullable:=item->'nullable';
      IF k IS NOT NULL AND k<>'' THEN result:=result||jsonb_build_object(k,jsonb_build_array(typ,nullable)); END IF;
    END LOOP;
  ELSIF provider='CARTO' AND jsonb_typeof(raw->'fields')='object' THEN
    FOR k,item IN SELECT key,value FROM jsonb_each(raw->'fields') LOOP
      typ:=coalesce(item->>'pgtype',item->>'type');
      result:=result||jsonb_build_object(k,jsonb_build_array(typ,NULL));
    END LOOP;
  END IF;
  RETURN nullif(result,'{}'::jsonb);
END $$;

-- A null observation means evidence is insufficient and must not clear an active condition.
CREATE OR REPLACE FUNCTION evaluate_incident_policies() RETURNS void LANGUAGE plpgsql AS $$
DECLARE o record; c record; iid bigint; fp text; sev text; ttl text; p record;
BEGIN
  IF NOT pg_try_advisory_xact_lock(7812460091) THEN RETURN; END IF;
  UPDATE incidents i SET status='resolved',resolved_at=now(),updated_at=now()
    FROM incident_conditions cond,sources s
    WHERE cond.incident_id=i.id AND cond.active AND i.source_id=s.id AND NOT s.enabled AND i.status<>'resolved';
  UPDATE incident_conditions cond SET active=false
    FROM incidents i JOIN sources s ON s.id=i.source_id
    WHERE cond.incident_id=i.id AND cond.active AND NOT s.enabled;
  FOR o IN
    WITH facts AS MATERIALIZED (
      SELECT s.id,s.provider,s.created_at,
        (SELECT max(finished_at) FROM ingestion_runs WHERE source_id=s.id AND mode<>'raw_replay' AND state IN ('succeeded','partial')) AS last_success,
        (SELECT coalesce(jsonb_agg(to_jsonb(r) ORDER BY r.finished_at DESC,r.id DESC),'[]'::jsonb)
          FROM (SELECT id,state,mode,finished_at,records_fetched,pages_fetched,metadata_sha256 FROM ingestion_runs
            WHERE source_id=s.id AND mode<>'raw_replay' AND finished_at IS NOT NULL AND state IN ('succeeded','partial','failed')
            ORDER BY finished_at DESC,id DESC LIMIT 100) r) AS runs,
        (SELECT coalesce(jsonb_agg(to_jsonb(h) ORDER BY h.finished_at DESC,h.id DESC),'[]'::jsonb)
          FROM (
            (SELECT id,finished_at,metadata_sha256 FROM ingestion_runs WHERE source_id=s.id
              AND mode<>'raw_replay' AND finished_at IS NOT NULL AND metadata_sha256 IS NOT NULL
              ORDER BY finished_at DESC,id DESC LIMIT 1)
            UNION ALL
            (SELECT id,finished_at,metadata_sha256 FROM ingestion_runs WHERE source_id=s.id
              AND mode<>'raw_replay' AND finished_at IS NOT NULL AND metadata_sha256 IS NOT NULL
              AND metadata_sha256<>(SELECT metadata_sha256 FROM ingestion_runs WHERE source_id=s.id
                AND mode<>'raw_replay' AND finished_at IS NOT NULL AND metadata_sha256 IS NOT NULL
                ORDER BY finished_at DESC,id DESC LIMIT 1)
              ORDER BY finished_at DESC,id DESC LIMIT 1)
          ) h) AS schemas,
        (SELECT coalesce(jsonb_agg(to_jsonb(h) ORDER BY h.observed_at DESC,h.id DESC),'[]'::jsonb)
          FROM (SELECT id,observed_at,(dimensions->>'record_quality')::double precision AS score
            FROM source_reliability_snapshots WHERE source_id=s.id AND dimensions->>'record_quality' IS NOT NULL
            ORDER BY observed_at DESC,id DESC LIMIT 2) h) AS health,
        (SELECT coalesce(jsonb_agg(to_jsonb(h) ORDER BY h.observed_at DESC,h.run_id DESC),'[]'::jsonb)
          FROM (SELECT run_id, max(observed_at) AS observed_at,
             100.0*sum(populated)/nullif(sum(total),0) AS pct
             FROM source_field_completeness_snapshots WHERE source_id=s.id
             GROUP BY run_id ORDER BY max(observed_at) DESC,run_id DESC LIMIT 2) h) AS completeness
      FROM sources s WHERE s.enabled
    )
    SELECT f.*,ap.kind,ap.threshold FROM facts f CROSS JOIN alert_policies ap
    WHERE ap.enabled AND ap.kind<>'worker_failure'
  LOOP
    fp:='quality:'||o.kind||':'||o.id; c:=NULL;
    -- c is populated below with a breach flag and sanitized evidence.
    IF o.kind='stale_source' THEN
      SELECT extract(epoch FROM (now()-coalesce(o.last_success,o.created_at)))/3600 > o.threshold AS breach,
        jsonb_build_object('lastSuccess',o.last_success,'thresholdHours',o.threshold) AS evidence INTO c;
    ELSIF o.kind='source_unavailable' THEN
      SELECT CASE WHEN o.runs->0->>'state' <> 'failed' THEN false
          WHEN count(*) >= o.threshold THEN bool_and(x->>'state'='failed') ELSE NULL END AS breach,
        jsonb_build_object('requiredFailures',o.threshold,'sampleCount',count(*)) AS evidence INTO c
      FROM (SELECT value AS x FROM jsonb_array_elements(o.runs) WITH ORDINALITY a(value,n) WHERE n<=o.threshold) q;
    ELSIF o.kind='volume_change' THEN
      SELECT CASE WHEN count(*)=2 AND min(x->>'mode')=max(x->>'mode') AND min(x->>'pages_fetched')=max(x->>'pages_fetched')
        AND (o.runs->1->>'records_fetched')::numeric>0
        THEN abs((o.runs->0->>'records_fetched')::numeric-(o.runs->1->>'records_fetched')::numeric)*100
          /(o.runs->1->>'records_fetched')::numeric >= o.threshold ELSE NULL END AS breach,
        jsonb_build_object('latest',o.runs->0->'records_fetched','previous',o.runs->1->'records_fetched','thresholdPercent',o.threshold) AS evidence INTO c
      FROM (SELECT value AS x FROM jsonb_array_elements(o.runs) WITH ORDINALITY a(value,n) WHERE n<=2 AND value->>'state'='succeeded') q;
    ELSIF o.kind='completeness_degradation' THEN
      SELECT CASE WHEN o.completeness->1->>'pct' IS NOT NULL AND o.completeness->0->>'pct' IS NOT NULL
        THEN (o.completeness->1->>'pct')::numeric-(o.completeness->0->>'pct')::numeric >= o.threshold ELSE NULL END AS breach,
        jsonb_build_object('latestPercent',o.completeness->0->'pct','previousPercent',o.completeness->1->'pct','thresholdPoints',o.threshold) AS evidence INTO c;
    ELSIF o.kind='confidence_degradation' THEN
      SELECT CASE WHEN o.health->1->>'score' IS NOT NULL THEN
        (o.health->1->>'score')::numeric-(o.health->0->>'score')::numeric >= o.threshold ELSE NULL END AS breach,
        jsonb_build_object('latestScore',o.health->0->'score','previousScore',o.health->1->'score','thresholdPoints',o.threshold) AS evidence INTO c;
    ELSIF o.kind='breaking_schema' THEN
      DECLARE before_fields jsonb; after_fields jsonb; breaking boolean;
      BEGIN
        SELECT incident_schema_fields(o.provider,schema) INTO after_fields FROM schema_snapshots
          WHERE source_id=o.id AND schema_sha256=o.schemas->0->>'metadata_sha256';
        SELECT incident_schema_fields(o.provider,schema) INTO before_fields FROM schema_snapshots
          WHERE source_id=o.id AND schema_sha256=o.schemas->1->>'metadata_sha256';
        IF o.schemas->0->>'metadata_sha256'=o.schemas->1->>'metadata_sha256' THEN breaking:=false;
        ELSIF before_fields IS NULL OR after_fields IS NULL THEN breaking:=NULL;
        ELSE
          SELECT EXISTS(SELECT 1 FROM jsonb_each(before_fields) b
            WHERE NOT (after_fields ? b.key) OR b.value->0 IS DISTINCT FROM after_fields->b.key->0
              OR (b.value->1='true'::jsonb AND after_fields->b.key->1='false'::jsonb)) INTO breaking;
        END IF;
        SELECT breaking AS breach,jsonb_build_object('previousHash',o.schemas->1->'metadata_sha256',
          'latestHash',o.schemas->0->'metadata_sha256') AS evidence INTO c;
      END;
    END IF;
    IF c.breach IS NULL THEN CONTINUE; END IF;
    IF c.breach THEN
      SELECT incident_id INTO iid FROM incident_conditions WHERE fingerprint=fp AND active;
      IF o.kind='breaking_schema' AND iid IS NOT NULL AND EXISTS (
        SELECT 1 FROM incidents WHERE id=iid AND details->>'latestHash' IS DISTINCT FROM c.evidence->>'latestHash'
      ) THEN
        UPDATE incidents SET status='resolved',resolved_at=now(),updated_at=now() WHERE id=iid AND status<>'resolved';
        UPDATE incident_conditions SET active=false WHERE fingerprint=fp;
        iid:=NULL;
      END IF;
      IF iid IS NULL THEN
        SELECT id INTO iid FROM incidents WHERE fingerprint=fp AND status IN ('open','acknowledged') LIMIT 1;
      END IF;
      IF iid IS NULL THEN
        sev:=CASE WHEN o.kind IN ('source_unavailable','breaking_schema') THEN 'error' ELSE 'warning' END;
        ttl:=replace(o.kind,'_',' ')||' for '||o.id;
        INSERT INTO incidents(source_id,kind,severity,status,fingerprint,title,details)
          VALUES(o.id,o.kind,sev,'open',fp,ttl,c.evidence) RETURNING id INTO iid;
      ELSE
        UPDATE incidents SET details=c.evidence,updated_at=now() WHERE id=iid AND status<>'resolved';
      END IF;
      INSERT INTO incident_conditions(fingerprint,incident_id,active) VALUES(fp,iid,true)
        ON CONFLICT(fingerprint) DO UPDATE SET incident_id=excluded.incident_id,active=true;
    ELSE
      SELECT incident_id INTO iid FROM incident_conditions WHERE fingerprint=fp AND active;
      IF iid IS NOT NULL THEN
        UPDATE incidents SET status='resolved',resolved_at=now(),updated_at=now() WHERE id=iid AND status<>'resolved';
        UPDATE incident_conditions SET active=false WHERE fingerprint=fp;
      END IF;
    END IF;
  END LOOP;
  -- Queue each active incident once per cooldown, including worker failures.
  FOR p IN SELECT i.id,i.source_id,i.kind,i.severity,i.status,i.title,a.channels,a.cooldown_seconds
    FROM incidents i JOIN alert_policies a ON a.kind=i.kind
    LEFT JOIN incident_notification_state n ON n.incident_id=i.id
    WHERE a.enabled AND cardinality(a.channels)>0 AND i.status IN ('open','acknowledged')
      AND (n.last_enqueued_at IS NULL OR n.last_enqueued_at<=now()-a.cooldown_seconds*interval '1 second')
  LOOP
    INSERT INTO incident_notifications(incident_id,channel,payload)
      SELECT p.id,ch,jsonb_build_object('incidentId',p.id,'sourceId',p.source_id,'kind',p.kind,
        'severity',p.severity,'status',p.status,'title',p.title) FROM (SELECT DISTINCT unnest(p.channels) AS ch) channels;
    INSERT INTO incident_notification_state(incident_id,last_enqueued_at) VALUES(p.id,now())
      ON CONFLICT(incident_id) DO UPDATE SET last_enqueued_at=excluded.last_enqueued_at;
    INSERT INTO incident_timeline(incident_id,event_type,details)
      VALUES(p.id,'notification_queued',jsonb_build_object('channels',p.channels));
  END LOOP;
END $$;

CREATE OR REPLACE FUNCTION capture_notification_timeline() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.state IS DISTINCT FROM NEW.state AND NEW.state IN ('sent','failed') THEN
    INSERT INTO incident_timeline(incident_id,event_type,details)
      VALUES(NEW.incident_id,'notification_'||NEW.state,jsonb_build_object('channel',NEW.channel,'attempts',NEW.attempts));
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS notification_timeline_capture ON incident_notifications;
CREATE TRIGGER notification_timeline_capture AFTER UPDATE OF state ON incident_notifications
  FOR EACH ROW EXECUTE FUNCTION capture_notification_timeline();
