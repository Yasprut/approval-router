-- Additional operator checks are shared, mutable and independent of publication.
CREATE TABLE operator_research_scenarios (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
    scenarios_json bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO operator_research_scenarios (singleton, scenarios_json) VALUES (true, convert_to('[]', 'UTF8'));
