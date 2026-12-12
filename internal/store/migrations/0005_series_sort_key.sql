-- 0005 标题排序键：拼音化后的比较键，只用于「标题」排序。
-- 归并键仍是 sort_title，避免升级后同一系列被拆成两个。
ALTER TABLE series ADD COLUMN sort_key TEXT NOT NULL DEFAULT '';

CREATE INDEX idx_series_sort_key ON series (sort_key);
