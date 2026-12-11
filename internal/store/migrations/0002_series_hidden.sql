-- 0002 系列「从书架移除」：只隐藏记录，不动原始文件。
ALTER TABLE series ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;

CREATE INDEX idx_series_hidden ON series (hidden);
