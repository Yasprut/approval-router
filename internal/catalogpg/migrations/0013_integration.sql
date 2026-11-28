CREATE TABLE integration_operations (
 id text PRIMARY KEY,
 source_id text NOT NULL,
 request_path text NOT NULL,
 idempotency_key text NOT NULL,
 request_sha256 text NOT NULL,
 request_json jsonb NOT NULL,
 status text NOT NULL DEFAULT 'received' CHECK(status IN ('received','processing','applied','failed')),
 status_revision bigint NOT NULL DEFAULT 1,
 result_json jsonb,
 error_json jsonb,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(source_id,request_path,idempotency_key)
);
CREATE INDEX integration_operations_pending ON integration_operations(created_at,id)
 WHERE status IN ('received','processing');

CREATE TABLE integration_entities (
 kind text NOT NULL CHECK(kind IN ('category','resource','relation')),
 id text NOT NULL,
 source_id text NOT NULL,
 external_id text NOT NULL,
 revision bigint NOT NULL DEFAULT 0 CHECK(revision >= 0),
 deleted boolean NOT NULL DEFAULT false,
 PRIMARY KEY(kind,id),
 UNIQUE(source_id,kind,external_id)
);

-- Revisions follow the published graph, including edits through the cabinet.
-- Otherwise a stale integration client could overwrite a human's newer edit.
CREATE FUNCTION integration_entity_value(g jsonb, k text, uid text) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
 SELECT CASE WHEN k='resource' THEN
   (SELECT jsonb_build_object('resource',r,'assignments',
     COALESCE((SELECT jsonb_agg(a ORDER BY a->>'id')
       FROM jsonb_array_elements(COALESCE(NULLIF(g->'assignments','null'),'[]')) a
       WHERE a->>'resource_id'=uid),'[]'::jsonb))
    FROM jsonb_array_elements(COALESCE(NULLIF(g->'resources','null'),'[]')) r
    WHERE r->>'id'=uid)
 ELSE
   (SELECT r FROM jsonb_array_elements(COALESCE(NULLIF(g->
     (CASE k WHEN 'category' THEN 'categories' ELSE 'uses' END),'null'),'[]')) r
    WHERE r->>'id'=uid)
 END
$$;

CREATE FUNCTION integration_follow_publication() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE before_graph jsonb := '{}'::jsonb; after_graph jsonb := '{}'::jsonb;
BEGIN
 IF OLD.version_id IS NOT DISTINCT FROM NEW.version_id THEN RETURN NEW; END IF;
 IF OLD.version_id IS NOT NULL THEN
   SELECT convert_from(snapshot_json,'UTF8')::jsonb INTO before_graph
   FROM catalog_versions WHERE id=OLD.version_id;
 END IF;
 IF NEW.version_id IS NOT NULL THEN
   SELECT convert_from(snapshot_json,'UTF8')::jsonb INTO after_graph
   FROM catalog_versions WHERE id=NEW.version_id;
 END IF;
 UPDATE integration_entities e SET revision=e.revision+1,
   deleted=integration_entity_value(after_graph,e.kind,e.id) IS NULL
 WHERE integration_entity_value(before_graph,e.kind,e.id)
   IS DISTINCT FROM integration_entity_value(after_graph,e.kind,e.id);
 RETURN NEW;
END $$;
CREATE TRIGGER integration_follow_publication AFTER UPDATE OF version_id
 ON active_catalog_version FOR EACH ROW EXECUTE FUNCTION integration_follow_publication();
