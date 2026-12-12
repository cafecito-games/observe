CREATE TRIGGER IF NOT EXISTS logs_ad AFTER DELETE ON logs BEGIN
    INSERT INTO logs_fts(logs_fts, rowid, body, attrs_json) VALUES('delete', old.id, old.body, old.attrs_json);
END;
