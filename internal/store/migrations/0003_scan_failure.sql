-- 0003 扫描问题记录：每次扫描替换该库的失败清单，便于在设置页看到哪些文件没读出来。
CREATE TABLE scan_failure (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    library_id INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    path       TEXT    NOT NULL,
    reason     TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE INDEX idx_scan_failure_library ON scan_failure (library_id, id);
