CREATE TABLE resume_versions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id integer NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    name varchar(100) NOT NULL,
    content bytea NOT NULL CHECK(octet_length(content) BETWEEN 1 AND 2097152),
    kind text NOT NULL CHECK(kind IN ('pdf','text')),
    created_at timestamptz NOT NULL DEFAULT now(),
    is_default boolean NOT NULL DEFAULT false,
    removed_at timestamptz,
    UNIQUE (user_id,id),
    CHECK (removed_at IS NULL OR NOT is_default)
);
CREATE UNIQUE INDEX resume_default ON resume_versions(user_id) WHERE is_default;

ALTER TABLE job_applications ADD COLUMN resume_id bigint,
    ADD FOREIGN KEY(user_id,resume_id) REFERENCES resume_versions(user_id,id);

CREATE FUNCTION protect_resume_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'a submitted resume cannot be changed';
END $$;
CREATE TRIGGER immutable_resume BEFORE UPDATE OF name,user_id,id,kind,content,created_at ON resume_versions
    FOR EACH ROW EXECUTE FUNCTION protect_resume_version();
CREATE TRIGGER immutable_submission BEFORE UPDATE OF resume_id ON job_applications
    FOR EACH ROW WHEN (OLD.resume_id IS DISTINCT FROM NEW.resume_id) EXECUTE FUNCTION protect_resume_version();
