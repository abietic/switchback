-- migrate:up
-- Stop admission and drain the old Backend before changing its ON CONFLICT key.
LOCK TABLE first_report_capacity_reservations IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM first_report_capacity_reservations) THEN
        RAISE EXCEPTION 'drain Engine reservations before installing subscription slots';
    END IF;
END $$;
ALTER TABLE first_report_capacity_reservations
    DROP CONSTRAINT first_report_capacity_reservations_engine_id_key,
    ADD COLUMN slot smallint NOT NULL DEFAULT 1 CHECK (slot IN (1,2)),
    ADD CONSTRAINT first_report_engine_slot UNIQUE (engine_id,slot);

-- migrate:down
LOCK TABLE first_report_capacity_reservations IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM first_report_capacity_reservations) THEN
        RAISE EXCEPTION 'drain Engine reservations before restoring single-slot admission';
    END IF;
END $$;
ALTER TABLE first_report_capacity_reservations DROP COLUMN slot,
    ADD CONSTRAINT first_report_capacity_reservations_engine_id_key UNIQUE(engine_id);
