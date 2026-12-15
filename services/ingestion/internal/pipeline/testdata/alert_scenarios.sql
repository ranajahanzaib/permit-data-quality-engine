INSERT INTO sources(id,provider,created_at) VALUES
 ('city','Socrata',now()),('offline','Socrata',now()),('stale','Socrata',now()-interval '3 days');
INSERT INTO ingestion_runs VALUES
 ('00000000-0000-0000-0000-000000000001','city','snapshot','succeeded',now()-interval '2 hours',100,1,'a'),
 ('00000000-0000-0000-0000-000000000002','city','snapshot','succeeded',now()-interval '30 minutes',50,1,'b'),
 ('00000000-0000-0000-0000-000000000008','city','snapshot','succeeded',now()-interval '1 hour',100,1,'b'),
 ('00000000-0000-0000-0000-000000000003','offline','snapshot','failed',now()-interval '3 hours',0,0,NULL),
 ('00000000-0000-0000-0000-000000000004','offline','snapshot','failed',now()-interval '2 hours',0,0,NULL),
 ('00000000-0000-0000-0000-000000000005','offline','snapshot','failed',now()-interval '1 hour',0,0,NULL);
INSERT INTO schema_snapshots VALUES
 ('city','a','{"columns":[{"fieldName":"id","dataTypeName":"text"}]}'),
 ('city','b','{"columns":[{"fieldName":"id","dataTypeName":"number"}]}');
INSERT INTO source_reliability_snapshots(source_id,observed_at,dimensions,provisional) VALUES
 ('city',now()-interval '2 hours','{"record_quality":90}',false),('city',now()-interval '1 hour','{"record_quality":60}',false);
INSERT INTO source_field_completeness_snapshots(source_id,run_id,observed_at,populated,total) VALUES
 ('city','00000000-0000-0000-0000-000000000001',now()-interval '2 hours',90,100),
 ('city','00000000-0000-0000-0000-000000000002',now()-interval '1 hour',60,100);
UPDATE alert_policies SET channels=ARRAY['webhook:ops'] WHERE kind<>'worker_failure';
SELECT evaluate_incident_policies();
DO $$ BEGIN
 IF (SELECT count(*) FROM incidents WHERE status='open')<>6 THEN RAISE EXCEPTION 'expected six incidents'; END IF;
 IF (SELECT count(*) FROM incident_notifications)<>6 THEN RAISE EXCEPTION 'expected six notifications'; END IF;
END $$;
SELECT evaluate_incident_policies();
DO $$ BEGIN
 IF (SELECT count(*) FROM incidents)<>6 OR (SELECT count(*) FROM incident_notifications)<>6
   THEN RAISE EXCEPTION 'deduplication or cooldown failed'; END IF;
END $$;
UPDATE incident_notification_state SET last_enqueued_at=now()-interval '2 hours';
SELECT evaluate_incident_policies();
DO $$ BEGIN
 IF (SELECT count(*) FROM incidents)<>6 OR (SELECT count(*) FROM incident_notifications)<>12
   THEN RAISE EXCEPTION 'cooldown renewal failed'; END IF;
END $$;
UPDATE incident_notifications SET state='sent',attempts=1 WHERE id=(SELECT min(id) FROM incident_notifications);
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM incident_timeline WHERE event_type='notification_sent')
   THEN RAISE EXCEPTION 'delivery timeline missing'; END IF;
END $$;
INSERT INTO ingestion_runs VALUES
 ('00000000-0000-0000-0000-000000000006','city','snapshot','succeeded',now(),50,1,'c'),
 ('00000000-0000-0000-0000-000000000007','offline','snapshot','succeeded',now(),10,1,NULL);
INSERT INTO schema_snapshots VALUES ('city','c','{"columns":[{"fieldName":"id","dataTypeName":"number"}]}');
UPDATE sources SET created_at=now() WHERE id='stale';
INSERT INTO source_reliability_snapshots(source_id,observed_at,dimensions,provisional) VALUES ('city',now(),'{"record_quality":60}',false);
INSERT INTO source_field_completeness_snapshots(source_id,run_id,observed_at,populated,total)
 VALUES ('city','00000000-0000-0000-0000-000000000006',now(),60,100);
SELECT evaluate_incident_policies();
DO $$ BEGIN
 IF (SELECT count(*) FROM incidents WHERE status='resolved')<>6 THEN RAISE EXCEPTION 'recovery failed'; END IF;
 IF (SELECT count(*) FROM incident_timeline WHERE event_type='status_changed')<>6 THEN RAISE EXCEPTION 'timeline missing'; END IF;
END $$;
