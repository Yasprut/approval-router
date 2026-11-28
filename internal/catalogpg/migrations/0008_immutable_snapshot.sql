-- A frozen snapshot is append-only. This permits reusing its verified bytes
-- while every calculation still reads the current active pointer/metadata.
CREATE FUNCTION protect_catalog_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF ROW(NEW.id, NEW.snapshot_json, NEW.snapshot_sha256,
         NEW.expected_projection_sha256, NEW.expected_model_sha256, NEW.expected_relationship_count)
     IS DISTINCT FROM
     ROW(OLD.id, OLD.snapshot_json, OLD.snapshot_sha256,
         OLD.expected_projection_sha256, OLD.expected_model_sha256, OLD.expected_relationship_count)
     OR (OLD.state = 'prepared' AND ROW(NEW.state, NEW.openfga_store_id, NEW.openfga_model_id)
         IS DISTINCT FROM ROW(OLD.state, OLD.openfga_store_id, OLD.openfga_model_id)) THEN
    RAISE EXCEPTION 'catalog snapshot % is immutable; prepare a new version', OLD.id;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER immutable_catalog_snapshot BEFORE UPDATE ON catalog_versions
  FOR EACH ROW EXECUTE FUNCTION protect_catalog_snapshot();
