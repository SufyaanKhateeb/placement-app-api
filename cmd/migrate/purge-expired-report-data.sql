\set ON_ERROR_STOP on
-- Run with the migration connection on the reporting retention schedule.
-- Optional event expiry is enforced for reads even between sweep runs.
BEGIN;
DO $$
DECLARE workspace_id bigint;
BEGIN
    FOR workspace_id IN SELECT id FROM organizations LOOP
        PERFORM set_config('placement.organization_id', workspace_id::text, true);
        DELETE FROM activity_events e
        WHERE e.organization_id=workspace_id
          AND e.received_at < now()-make_interval(days=>coalesce(
              (SELECT retention_days FROM activity_policy WHERE organization_id=workspace_id),30));
        DELETE FROM report_exports WHERE organization_id=workspace_id AND expires_at<=now();
        DELETE FROM application_followup_previews WHERE organization_id=workspace_id AND expires_at<=now();
    END LOOP;
END $$;
COMMIT;
