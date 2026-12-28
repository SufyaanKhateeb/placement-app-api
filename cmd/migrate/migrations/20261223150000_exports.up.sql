BEGIN;
INSERT INTO access_permissions(key,label) VALUES('reports.export','Export aggregate placement reports');
CREATE TABLE report_exports (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 organization_id bigint NOT NULL DEFAULT active_organization_id() REFERENCES organizations,
 account_type text NOT NULL, account_id integer NOT NULL,
 kind text NOT NULL, report_id bigint NOT NULL, format text NOT NULL CHECK(format IN ('csv','xlsx')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 expires_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '24 hours',
 payload bytea NOT NULL,
 FOREIGN KEY(organization_id,account_type,account_id) REFERENCES organization_memberships ON DELETE CASCADE
);
CREATE INDEX report_export_expiry ON report_exports(organization_id,expires_at);
ALTER TABLE report_exports ENABLE ROW LEVEL SECURITY;
ALTER TABLE report_exports FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON report_exports USING(organization_id=active_organization_id());
COMMIT;
