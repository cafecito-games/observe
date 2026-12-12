CREATE INDEX IF NOT EXISTS idx_events_sym_status ON events(project_id, symbolication_status, ts_ns DESC);
