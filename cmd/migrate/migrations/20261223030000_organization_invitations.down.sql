BEGIN;
DO $$ BEGIN
    IF EXISTS (SELECT FROM organization_invitations WHERE expires_at > now()) THEN
        RAISE EXCEPTION 'Withdraw or expire active organization invitations before rollback';
    END IF;
END $$;
DROP TABLE organization_invitations;
COMMIT;
