BEGIN;
DROP TABLE report_dashboard_history,report_dashboards;
DELETE FROM access_role_permissions WHERE permission_key IN ('reports.query','reports.share');
DELETE FROM access_permissions WHERE key IN ('reports.query','reports.share');
COMMIT;
