-- 0004 系列收藏：只是书架上的标记与筛选条件，不涉及原始文件。
ALTER TABLE series ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0;

CREATE INDEX idx_series_favorite ON series (favorite);
