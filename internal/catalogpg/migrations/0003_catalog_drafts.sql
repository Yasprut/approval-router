-- Mutable operator drafts are separate from immutable, prepared versions.
CREATE TABLE catalog_drafts (
    id text PRIMARY KEY CHECK (id <> ''),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    graph_json bytea NOT NULL,
    graph_sha256 text NOT NULL CHECK (length(graph_sha256) = 64),
    updated_at timestamptz NOT NULL DEFAULT now()
);
