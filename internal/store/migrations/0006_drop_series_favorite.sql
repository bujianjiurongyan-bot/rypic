-- 0006 去掉系列收藏：功能已移除，标记与索引一并清理。
DROP INDEX IF EXISTS idx_series_favorite;

ALTER TABLE series DROP COLUMN favorite;
