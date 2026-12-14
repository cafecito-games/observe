CREATE INDEX IF NOT EXISTS idx_tx_ts ON transactions(ts_ns DESC, trace_id ASC) WHERE trace_id != '';
