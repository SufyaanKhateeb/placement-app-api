CREATE TABLE seeker_saved_jobs (
    user_id integer NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    public_job_id bigint NOT NULL REFERENCES public_jobs(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, public_job_id)
);
CREATE TABLE seeker_followed_employers (
    user_id integer NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
    employer_id bigint NOT NULL REFERENCES public_employers(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, employer_id)
);
CREATE TABLE seeker_recommendation_preferences (
    user_id integer PRIMARY KEY REFERENCES app_user(id) ON DELETE CASCADE,
    personalized boolean NOT NULL
);
