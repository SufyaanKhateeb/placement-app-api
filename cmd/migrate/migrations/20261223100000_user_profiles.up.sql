-- Personal content survives a membership change. Sharing is opt-in for a single
-- organization and never grants access to the author's institutional records.
CREATE TABLE user_profiles (
    user_id integer PRIMARY KEY REFERENCES app_user(id) ON DELETE CASCADE,
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    document jsonb NOT NULL CHECK (jsonb_typeof(document) = 'object'),
    shared_organization_id bigint REFERENCES organizations(id) ON DELETE SET NULL
);
