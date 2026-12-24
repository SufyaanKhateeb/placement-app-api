BEGIN;
ALTER TABLE job_opportunities ADD COLUMN employer_url text NOT NULL DEFAULT '',
 ADD CONSTRAINT one_application_channel CHECK(employer_url='' OR (post_kind='job' AND application_form_id IS NULL AND employer_url LIKE 'https://%'));
INSERT INTO access_permissions(key,label) VALUES('applications.verify','Reconcile employer receipts');
CREATE TABLE external_evidence (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 organization_id bigint NOT NULL DEFAULT active_organization_id(),
 user_id int NOT NULL, job_id bigint NOT NULL, submitted boolean NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 verifier_type text, verifier_id int, reference text,
 FOREIGN KEY(organization_id,user_id,job_id) REFERENCES job_deliveries(organization_id,user_id,job_id) ON DELETE CASCADE,
 CHECK((verifier_type IS NULL AND verifier_id IS NULL AND reference IS NULL) OR
 (verifier_type IS NOT NULL AND verifier_id IS NOT NULL AND reference IS NOT NULL AND length(trim(reference)) BETWEEN 1 AND 160))
);
CREATE INDEX claim_order ON external_evidence(organization_id,job_id,user_id,(verifier_id IS NOT NULL) DESC,id DESC);
ALTER TABLE external_evidence ENABLE ROW LEVEL SECURITY;
ALTER TABLE external_evidence FORCE ROW LEVEL SECURITY;
CREATE POLICY organization_scope ON external_evidence USING(organization_id=active_organization_id());
-- Authoritative employer corrections outrank earlier and later student reports.
CREATE VIEW external_claims WITH (security_invoker=true) AS
 SELECT DISTINCT ON(job_id,user_id) organization_id,job_id,user_id,submitted,recorded_at,verifier_id IS NOT NULL AS verified
 FROM external_evidence ORDER BY job_id,user_id,(verifier_id IS NOT NULL) DESC,id DESC;
CREATE VIEW internal_receipts WITH (security_invoker=true) AS
 SELECT a.organization_id,a.job_id,a.user_id,a.id,a.applied_at,a.form_self_reported,
 (SELECT count(*) FROM job_application_history h WHERE h.application_id=a.id AND h.kind='update') AS updates
 FROM job_applications a;
COMMIT;
