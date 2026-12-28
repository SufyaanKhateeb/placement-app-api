BEGIN;
DELETE FROM notifications WHERE kind IN ('feed_reply','feed_mention');
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'job_delivered','application_questions_changed','form_submitted','form_resubmitted',
    'form_approved','form_changes_requested'
));
DROP TRIGGER protect_published_job_audience ON job_opportunities;
DROP FUNCTION protect_published_job_audience();
ALTER TABLE job_opportunities DROP COLUMN poll_question;
DROP TABLE feed_reports,feed_replies,feed_actions;
DELETE FROM access_role_permissions WHERE permission_key='feed.moderate';
DELETE FROM access_permissions WHERE key='feed.moderate';
COMMIT;
