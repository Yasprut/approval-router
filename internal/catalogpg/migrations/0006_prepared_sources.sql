CREATE TABLE prepared_draft_sources (
    version_id text PRIMARY KEY REFERENCES catalog_versions(id),
    draft_id text NOT NULL,
    draft_revision bigint NOT NULL CHECK (draft_revision > 0)
);
