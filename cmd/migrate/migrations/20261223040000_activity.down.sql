BEGIN;
DROP FUNCTION record_activity(integer,bigint,text,text,uuid,timestamptz,int),expire_activity();
DROP TABLE activity_events,activity_choices,activity_policy;
COMMIT;
