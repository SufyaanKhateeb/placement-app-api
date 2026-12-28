BEGIN;
INSERT INTO access_permissions(key,label) VALUES
 ('reports.query','Write reporting SQL and manage personal dashboards'),
 ('reports.share','Share dashboards with reporting staff');

CREATE TABLE report_dashboards (
 organization_id bigint NOT NULL DEFAULT active_organization_id(),
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 owner_type text NOT NULL,
 owner_id integer NOT NULL,
 title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 100),
 shared boolean NOT NULL DEFAULT false,
 revision integer NOT NULL DEFAULT 1,
 panels jsonb NOT NULL CHECK (jsonb_typeof(panels)='array' AND jsonb_array_length(panels)<=24),
 updated_at timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY (organization_id,owner_type,owner_id) REFERENCES organization_memberships ON DELETE CASCADE,
 UNIQUE (organization_id,id)
);
CREATE INDEX dashboard_directory ON report_dashboards(organization_id,updated_at DESC);
ALTER TABLE report_dashboards ENABLE ROW LEVEL SECURITY;
ALTER TABLE report_dashboards FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON report_dashboards USING(organization_id=active_organization_id());

CREATE TABLE report_dashboard_history (
 organization_id bigint NOT NULL DEFAULT active_organization_id(),
 dashboard_id uuid NOT NULL,
 revision integer NOT NULL,
 title text NOT NULL,
 panels jsonb NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (organization_id,dashboard_id,revision),
 FOREIGN KEY (organization_id,dashboard_id) REFERENCES report_dashboards(organization_id,id) ON DELETE CASCADE
);
ALTER TABLE report_dashboard_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE report_dashboard_history FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON report_dashboard_history USING(organization_id=active_organization_id());
COMMIT;
