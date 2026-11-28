-- Older versions have no recorded model digest. They remain readable, but
-- cannot be newly prepared or activated until recreated from a fresh draft.
ALTER TABLE catalog_versions ADD COLUMN IF NOT EXISTS expected_model_sha256 text;
ALTER TABLE catalog_versions ADD CONSTRAINT expected_model_sha256_valid
    CHECK (expected_model_sha256 IS NULL OR length(expected_model_sha256) = 64);
