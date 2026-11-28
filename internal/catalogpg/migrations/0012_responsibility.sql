CREATE TABLE cabinet_responsibility (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), revision bigint NOT NULL DEFAULT 1,
 config_json jsonb NOT NULL DEFAULT '{"enabled":false,"chiefs":[],"areas":[],"grants":[],"owners":{},"category_access":[]}'
);
INSERT INTO cabinet_responsibility(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE cabinet_responsibility_events (
 id bigserial PRIMARY KEY, revision bigint NOT NULL, actor_id text NOT NULL,
 config_json jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE cabinet_area_approvals (
 pr_id text NOT NULL REFERENCES catalog_pull_requests(id), pr_revision bigint NOT NULL,
 candidate_id text NOT NULL, authority_revision bigint NOT NULL, area_id text NOT NULL,
 actor_id text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(pr_id,pr_revision,candidate_id,authority_revision,area_id,actor_id)
);
