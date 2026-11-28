CREATE INDEX integration_published_versions ON integration_operations ((result_json->>'catalog_version'))
 WHERE status='applied';
