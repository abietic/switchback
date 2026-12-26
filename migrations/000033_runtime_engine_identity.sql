-- migrate:up
-- Older runtimes have no durable Engine receipt. Never infer their owner
-- from the daemon currently attached to the Backend.
ALTER TABLE runtime_instances
    ADD COLUMN docker_engine_id text CHECK (length(docker_engine_id) BETWEEN 1 AND 128);

-- migrate:down
ALTER TABLE runtime_instances DROP COLUMN docker_engine_id;
