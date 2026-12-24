ALTER TABLE organization_memberships ADD COLUMN opportunity_alerts boolean NOT NULL DEFAULT true;
CREATE TABLE career_preferences (
    user_id integer PRIMARY KEY REFERENCES app_user(id) ON DELETE CASCADE,
    reduced_motion boolean NOT NULL,
    roles varchar(200) NOT NULL,
    locations varchar(200) NOT NULL,
    remote_ok boolean NOT NULL
);
