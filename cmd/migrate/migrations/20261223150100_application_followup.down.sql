BEGIN;
DELETE FROM notifications WHERE kind='application_reminder';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'job_delivered', 'application_questions_changed', 'form_submitted', 'form_resubmitted',
    'form_approved', 'form_changes_requested', 'feed_reply', 'feed_mention'
));
DROP TABLE application_followup_previews;
DELETE FROM access_role_permissions WHERE permission_key='reports.followup';
DELETE FROM access_permissions WHERE key='reports.followup';
COMMIT;
