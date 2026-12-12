-- 0007 书架用「已读」视图代替隐藏标记：是否读完按进度实时判断，不再存 series.hidden。
DROP INDEX IF EXISTS idx_series_hidden;

ALTER TABLE series DROP COLUMN hidden;
