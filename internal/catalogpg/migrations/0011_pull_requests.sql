-- Existing unowned drafts remain intact and are visible to administrators.
CREATE TABLE draft_branches (
 draft_id text PRIMARY KEY REFERENCES catalog_drafts(id),
 owner_id text NOT NULL CHECK (owner_id <> ''),
 base_version_id text NOT NULL,
 base_graph_json bytea NOT NULL
);
CREATE TABLE catalog_pull_requests (
 id text PRIMARY KEY CHECK (id <> ''),
 author_id text NOT NULL CHECK (author_id <> ''),
 title text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
 description text NOT NULL DEFAULT '',
 source_draft_id text NOT NULL REFERENCES catalog_drafts(id),
 source_draft_revision bigint NOT NULL,
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','rejected','published')),
 base_version_id text NOT NULL,
 base_graph_json bytea NOT NULL,
 graph_json bytea NOT NULL,
 candidate_version_id text REFERENCES catalog_versions(id),
 review_id text REFERENCES route_reviews(id),
 published_by text,
 published_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((status='published') = (published_at IS NOT NULL AND published_by IS NOT NULL))
);
CREATE INDEX catalog_pull_requests_queue ON catalog_pull_requests(status,updated_at DESC);
CREATE TABLE pull_request_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 pr_id text NOT NULL REFERENCES catalog_pull_requests(id),
 actor_id text NOT NULL CHECK (actor_id <> ''),
 kind text NOT NULL,
 message text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX pull_request_events_thread ON pull_request_events(pr_id,id);
