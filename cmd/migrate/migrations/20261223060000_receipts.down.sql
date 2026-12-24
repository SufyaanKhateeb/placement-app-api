BEGIN;
DROP VIEW internal_receipts,external_claims;
DROP TABLE external_evidence;
ALTER TABLE job_opportunities DROP COLUMN employer_url;
DELETE FROM access_role_permissions WHERE permission_key='applications.verify';
DELETE FROM access_permissions WHERE key='applications.verify';
COMMIT;
