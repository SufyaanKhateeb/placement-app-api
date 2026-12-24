BEGIN;
CREATE FUNCTION observe_bookmark() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE item feed_bookmarks;
BEGIN
 IF TG_OP='DELETE' THEN item:=OLD; ELSE item:=NEW; END IF;
 IF item.account_type='user' AND NOT item.staff_mode THEN
 PERFORM record_activity(item.account_id,item.job_id,CASE WHEN TG_OP='DELETE' THEN 'post_unsaved' ELSE 'post_saved' END,'server');
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER observe_bookmark AFTER INSERT OR DELETE ON feed_bookmarks FOR EACH ROW EXECUTE FUNCTION observe_bookmark();
COMMIT;
