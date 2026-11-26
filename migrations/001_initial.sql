CREATE TABLE users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email text NOT NULL UNIQUE CHECK (email = lower(email)),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    password_hash text NOT NULL,
    role text NOT NULL CHECK (role IN ('attendee', 'organizer')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    token_hash text PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_expiry_idx ON sessions(expires_at);

CREATE TABLE talks (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    abstract text NOT NULL CHECK (length(abstract) BETWEEN 1 AND 10000),
    speaker text NOT NULL CHECK (length(speaker) BETWEEN 1 AND 120),
    affiliation text NOT NULL DEFAULT '' CHECK (length(affiliation) <= 200),
    proposer_id bigint NOT NULL REFERENCES users(id),
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn', 'scheduled', 'canceled')),
    rejection_reason text NOT NULL DEFAULT '',
    starts_at timestamptz,
    ends_at timestamptz,
    location text NOT NULL DEFAULT '' CHECK (length(location) <= 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((starts_at IS NULL AND ends_at IS NULL)
        OR (starts_at IS NOT NULL AND ends_at IS NOT NULL AND ends_at > starts_at)),
    CHECK (status NOT IN ('scheduled', 'canceled')
        OR (starts_at IS NOT NULL AND ends_at IS NOT NULL AND length(location) > 0)),
    CHECK (status != 'rejected' OR length(rejection_reason) > 0)
);
CREATE INDEX talks_calendar_idx ON talks(starts_at) WHERE status IN ('scheduled', 'canceled');
CREATE INDEX talks_status_idx ON talks(status, created_at);

CREATE TABLE rsvps (
    user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    talk_id bigint NOT NULL REFERENCES talks(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, talk_id)
);
CREATE INDEX rsvps_talk_idx ON rsvps(talk_id);
