-- PostgreSQL CHECK accepts UNKNOWN, so the original comparison with NULL
-- allowed a prepared version without an OpenFGA store or model ID.
ALTER TABLE catalog_versions DROP CONSTRAINT prepared_has_projection;
ALTER TABLE catalog_versions ADD CONSTRAINT prepared_has_projection CHECK (
    (state = 'frozen' AND openfga_store_id IS NULL AND openfga_model_id IS NULL)
    OR
    (state = 'prepared' AND openfga_store_id IS NOT NULL AND openfga_store_id <> ''
        AND openfga_model_id IS NOT NULL AND openfga_model_id <> '')
);
