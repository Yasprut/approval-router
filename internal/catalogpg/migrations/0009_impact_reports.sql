-- Research reports never authorize publication or reference working requests.
CREATE TABLE IF NOT EXISTS policy_impact_reports (
 id text PRIMARY KEY CHECK (id <> ''),
 report_json bytea NOT NULL CHECK (octet_length(report_json) <= 8388608),
 result_sha256 text NOT NULL CHECK (length(result_sha256) = 64),
 created_at timestamptz NOT NULL DEFAULT now()
);
