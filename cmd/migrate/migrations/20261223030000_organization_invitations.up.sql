BEGIN;
-- A recipient may have no workspace yet. Like memberships, this directory
-- crosses workspaces. Only exact current verified identities can claim offers.
CREATE TABLE organization_invitations (
    organization_id BIGINT NOT NULL REFERENCES organizations(id),
    email TEXT NOT NULL CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 320),
    inviter_type TEXT NOT NULL,
    inviter_id INTEGER NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (organization_id, email),
    FOREIGN KEY (inviter_type, inviter_id) REFERENCES access_accounts ON DELETE CASCADE
);
CREATE INDEX organization_invitations_recipient ON organization_invitations(email, expires_at);
COMMIT;
