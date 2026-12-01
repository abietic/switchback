-- migrate:up

ALTER TABLE artifact_refs DROP CONSTRAINT artifact_refs_agent_turn_id_artifact_type_key;
ALTER TABLE artifact_refs ADD CONSTRAINT artifact_refs_report_key_valid CHECK (
    NOT (artifact_ref ? 'report_key') OR
    (artifact_type = 'report' AND jsonb_typeof(artifact_ref->'report_key') = 'string'
     AND artifact_ref->>'report_key' ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$')
);
CREATE UNIQUE INDEX artifact_refs_turn_slot ON artifact_refs
    (agent_turn_id, artifact_type, (coalesce(artifact_ref->>'report_key','') COLLATE "C"));

ALTER TABLE argus_report_review_jobs DROP CONSTRAINT argus_report_review_jobs_pkey,
    ADD PRIMARY KEY (task_id, task_revision, artifact_id);

-- migrate:down

-- Refuse a downgrade if existing multi-report deliveries cannot be represented.
ALTER TABLE argus_report_review_jobs DROP CONSTRAINT argus_report_review_jobs_pkey,
    ADD PRIMARY KEY (task_id, task_revision);
ALTER TABLE artifact_refs ADD UNIQUE (agent_turn_id, artifact_type);
DROP INDEX artifact_refs_turn_slot;
ALTER TABLE artifact_refs DROP CONSTRAINT artifact_refs_report_key_valid;
