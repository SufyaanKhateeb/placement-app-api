BEGIN;
SET LOCAL lock_timeout='10s';
LOCK TABLE synced_student_records IN ACCESS EXCLUSIVE MODE;

CREATE TABLE workspace_students (
    organization_id bigint NOT NULL DEFAULT active_organization_id() REFERENCES organizations,
    id bigint GENERATED ALWAYS AS IDENTITY,
    user_id integer REFERENCES app_user ON DELETE SET NULL,
    college_email text CHECK (college_email = lower(btrim(college_email)) AND college_email <> ''),
    first_name text,
    last_name text,
    PRIMARY KEY (organization_id,id),
    UNIQUE (organization_id,user_id)
);
CREATE INDEX student_claim_email ON workspace_students(organization_id,college_email);

-- Backfill every workspace under its own row policies, including multiple
-- HTTP sources for the same account. Do not infer links from email.
ALTER TABLE synced_student_records
    ADD COLUMN workspace_student_id bigint,
    ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT synced_student_records_user_id_fkey,
    ADD CONSTRAINT student_account_fk FOREIGN KEY (user_id) REFERENCES app_user ON DELETE SET NULL,
    DROP CONSTRAINT synced_student_records_pkey,
    DROP CONSTRAINT synced_student_records_source_user_id_key,
    ADD PRIMARY KEY (organization_id,source,student_id),
    ADD UNIQUE (organization_id,source,workspace_student_id),
    ADD FOREIGN KEY (organization_id,workspace_student_id) REFERENCES workspace_students;

DO $$
DECLARE org bigint;
BEGIN
    FOR org IN SELECT id FROM organizations LOOP
        PERFORM set_config('placement.organization_id',org::text,true);
        INSERT INTO workspace_students (organization_id,user_id)
        SELECT DISTINCT organization_id,user_id FROM synced_student_records WHERE organization_id=org;
        UPDATE synced_student_records s SET workspace_student_id=w.id
        FROM workspace_students w WHERE w.organization_id=org AND s.organization_id=org AND s.user_id=w.user_id;
    END LOOP;
END $$;
ALTER TABLE synced_student_records ALTER COLUMN workspace_student_id SET NOT NULL;

-- Source keys can refer to the same student without duplicating academics.
CREATE TABLE student_source_keys (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    source text NOT NULL,
    student_id text NOT NULL,
    workspace_student_id bigint NOT NULL,
    PRIMARY KEY (organization_id,source,student_id),
    UNIQUE (organization_id,source,workspace_student_id),
    FOREIGN KEY (organization_id,workspace_student_id) REFERENCES workspace_students
);
CREATE TABLE held_student_claims (
    organization_id bigint NOT NULL DEFAULT active_organization_id(),
    user_id integer NOT NULL REFERENCES app_user ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id,user_id),
    FOREIGN KEY (organization_id) REFERENCES organizations
);
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['workspace_students','student_source_keys','held_student_claims'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',t);
        EXECUTE format('CREATE POLICY organization_scope ON %I USING (organization_id=active_organization_id())',t);
    END LOOP;
END $$;

-- Keep the account projection used by eligibility and existing reports in sync.
CREATE FUNCTION project_student_account() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.workspace_student_id IS NULL THEN
        INSERT INTO workspace_students(organization_id,user_id) VALUES (NEW.organization_id,NEW.user_id)
        ON CONFLICT (organization_id,user_id) DO UPDATE SET user_id=excluded.user_id
        RETURNING id INTO NEW.workspace_student_id;
    ELSE
        SELECT user_id INTO STRICT NEW.user_id FROM workspace_students
        WHERE organization_id=NEW.organization_id AND id=NEW.workspace_student_id;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER student_account BEFORE INSERT OR UPDATE OF workspace_student_id ON synced_student_records
FOR EACH ROW EXECUTE FUNCTION project_student_account();

CREATE FUNCTION refresh_student_account() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE synced_student_records SET user_id=NEW.user_id
    WHERE organization_id=NEW.organization_id AND workspace_student_id=NEW.id;
    RETURN NEW;
END $$;
CREATE TRIGGER student_link AFTER UPDATE OF user_id ON workspace_students
FOR EACH ROW WHEN (OLD.user_id IS DISTINCT FROM NEW.user_id) EXECUTE FUNCTION refresh_student_account();
COMMIT;
