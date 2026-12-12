CREATE INDEX IF NOT EXISTS idx_events_trace ON events(trace_id) WHERE trace_id != '';
