CREATE TABLE IF NOT EXISTS catalog_versions (
    id text PRIMARY KEY CHECK (id <> ''),
    snapshot_json bytea NOT NULL,
    snapshot_sha256 text NOT NULL CHECK (length(snapshot_sha256) = 64),
    expected_projection_sha256 text NOT NULL CHECK (length(expected_projection_sha256) = 64),
    expected_model_sha256 text,
    expected_relationship_count integer NOT NULL CHECK (expected_relationship_count >= 0),
    state text NOT NULL DEFAULT 'frozen' CHECK (state IN ('frozen', 'prepared')),
    openfga_store_id text,
    openfga_model_id text,
    CONSTRAINT prepared_has_projection CHECK (
        (state = 'frozen' AND openfga_store_id IS NULL AND openfga_model_id IS NULL)
        OR
        (state = 'prepared' AND openfga_store_id IS NOT NULL AND openfga_store_id <> ''
            AND openfga_model_id IS NOT NULL AND openfga_model_id <> '')
    )
);

CREATE TABLE IF NOT EXISTS active_catalog_version (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    version_id text REFERENCES catalog_versions(id)
);

INSERT INTO active_catalog_version (singleton, version_id)
VALUES (true, NULL)
ON CONFLICT (singleton) DO NOTHING;

CREATE TABLE IF NOT EXISTS catalog_schema_migrations (
    name text PRIMARY KEY
);
