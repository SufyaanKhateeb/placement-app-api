BEGIN;

DROP INDEX feed_publication_idx;
DROP TABLE feed_bookmarks;
DELETE FROM access_role_permissions WHERE permission_key = 'feed.staff.view';
DELETE FROM access_permissions WHERE key = 'feed.staff.view';

COMMIT;
