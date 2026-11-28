-- Existing versions without a source cannot be distinguished from interrupted
-- draft preparations. Keep them readable, but require a new preparation before
-- publication. Existing active pointers remain unchanged.
ALTER TABLE catalog_versions ADD COLUMN source_kind text NOT NULL DEFAULT 'legacy'
    CHECK (source_kind IN ('legacy', 'snapshot', 'draft'));
UPDATE catalog_versions v SET source_kind = 'draft'
    WHERE EXISTS (SELECT 1 FROM prepared_draft_sources s WHERE s.version_id = v.id);
