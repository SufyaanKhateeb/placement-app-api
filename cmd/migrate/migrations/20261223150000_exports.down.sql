BEGIN;
DROP TABLE report_exports;
DELETE FROM access_role_permissions WHERE permission_key='reports.export';
DELETE FROM access_permissions WHERE key='reports.export';
COMMIT;
