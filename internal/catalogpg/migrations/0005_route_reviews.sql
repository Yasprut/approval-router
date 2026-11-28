CREATE TABLE route_reviews (
    id text PRIMARY KEY CHECK (id <> ''),
    candidate_version_id text NOT NULL REFERENCES catalog_versions(id),
    candidate_snapshot_sha256 text NOT NULL CHECK (length(candidate_snapshot_sha256) = 64),
    base_active_id text NOT NULL,
    suite_sha256 text NOT NULL CHECK (length(suite_sha256) = 64),
    availability_revision bigint NOT NULL CHECK (availability_revision >= 0),
    availability_date date NOT NULL,
    evaluated_at timestamptz NOT NULL,
    result_json bytea NOT NULL,
    result_sha256 text NOT NULL CHECK (length(result_sha256) = 64),
    passed boolean NOT NULL,
    published_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE preparation_failures (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    version_id text NOT NULL,
    message text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
