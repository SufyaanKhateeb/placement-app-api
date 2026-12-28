BEGIN;
-- Approval is an operator decision. No policy row means no measurement.
CREATE TABLE activity_policy (
 organization_id bigint PRIMARY KEY DEFAULT active_organization_id() REFERENCES organizations,
 approved_at timestamptz NOT NULL, approval_reference text NOT NULL CHECK(btrim(approval_reference)<>''),
 disabled_at timestamptz, retention_days int NOT NULL DEFAULT 30 CHECK(retention_days BETWEEN 1 AND 30)
);
CREATE TABLE activity_choices (
 organization_id bigint DEFAULT active_organization_id() REFERENCES organizations,
 user_id integer REFERENCES app_user ON DELETE CASCADE,
 actor uuid NOT NULL DEFAULT gen_random_uuid(), opted_out boolean NOT NULL DEFAULT false,
 reminders boolean NOT NULL DEFAULT true, PRIMARY KEY(organization_id,user_id), UNIQUE(organization_id,actor)
);
CREATE TABLE activity_events (
 organization_id bigint DEFAULT active_organization_id(), event_id uuid DEFAULT gen_random_uuid(),
 version int NOT NULL DEFAULT 1 CHECK(version=1), actor uuid NOT NULL, job_id bigint NOT NULL, revision int NOT NULL,
 event text NOT NULL, surface text NOT NULL, occurred_at timestamptz NOT NULL, received_at timestamptz NOT NULL DEFAULT now(),
 duration_ms int NOT NULL DEFAULT 0, PRIMARY KEY(organization_id,event_id),
 FOREIGN KEY(organization_id,actor) REFERENCES activity_choices(organization_id,actor) ON DELETE CASCADE,
 FOREIGN KEY(organization_id,job_id) REFERENCES job_opportunities(organization_id,id) ON DELETE CASCADE,
 CHECK((event='active_view' AND duration_ms BETWEEN 1 AND 15000) OR (event<>'active_view' AND duration_ms=0)),
 CHECK((surface='feed' AND event='post_impression') OR
 (surface='detail' AND event IN ('post_opened','active_view','apply_clicked','application_started')) OR
 (surface='server' AND event IN ('post_saved','post_unsaved','attachment_opened','external_redirect')))
);
CREATE INDEX activity_window ON activity_events(organization_id,job_id,occurred_at);
CREATE INDEX activity_expiry ON activity_events(organization_id,received_at);
DO $$ DECLARE t text; BEGIN
 FOREACH t IN ARRAY ARRAY['activity_policy','activity_choices','activity_events'] LOOP
 EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',t);
 EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',t);
 EXECUTE format('CREATE POLICY organization_scope ON %I USING (organization_id=active_organization_id())',t);
 END LOOP;
END $$;
CREATE FUNCTION expire_activity() RETURNS void LANGUAGE sql AS $$
 DELETE FROM activity_events WHERE received_at < now()-make_interval(days=>coalesce((SELECT retention_days FROM activity_policy),30))
$$;
CREATE FUNCTION record_activity(uid integer, opening bigint, kind text, channel text, eid uuid DEFAULT gen_random_uuid(),
 happened timestamptz DEFAULT clock_timestamp(), elapsed int DEFAULT 0) RETURNS void LANGUAGE plpgsql AS $$
DECLARE person uuid;
BEGIN
 IF NOT EXISTS (SELECT FROM activity_policy WHERE disabled_at IS NULL AND approved_at<=happened)
 OR NOT EXISTS (SELECT FROM job_deliveries d JOIN workspace_users u ON u.id=d.user_id
 WHERE d.user_id=uid AND d.job_id=opening AND (u.verified OR EXISTS (
 SELECT FROM form_verifications v JOIN form_submissions f ON f.id=v.submission_id WHERE f.user_id=u.id
 ))) THEN RETURN; END IF;
 INSERT INTO activity_choices(user_id) VALUES(uid) ON CONFLICT DO NOTHING;
 SELECT actor INTO person FROM activity_choices WHERE user_id=uid AND NOT opted_out FOR SHARE;
 IF person IS NULL THEN RETURN; END IF;
 INSERT INTO activity_events(event_id,actor,job_id,revision,event,surface,occurred_at,duration_ms)
 SELECT eid,person,id,revision,kind,channel,happened,elapsed FROM job_opportunities
 WHERE id=opening AND published_at<=happened AND deleted_at IS NULL
 ON CONFLICT DO NOTHING;
END $$;
COMMIT;
