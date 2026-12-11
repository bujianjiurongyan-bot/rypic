-- 0001 初始结构：对应需求文档第 9 节数据模型。
-- 约定：时间统一为 Unix 秒（INTEGER），文本均为 UTF-8。

-- 库根目录（用户授权的漫画目录）
CREATE TABLE library (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT    NOT NULL,
    root_path    TEXT    NOT NULL UNIQUE,
    created_at   INTEGER NOT NULL,
    last_scan_at INTEGER
);

-- 系列：一个文件夹 = 一个系列
CREATE TABLE series (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    library_id    INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    title         TEXT    NOT NULL,
    sort_title    TEXT    NOT NULL,
    writer        TEXT    NOT NULL DEFAULT '',
    cover_book_id INTEGER,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    UNIQUE (library_id, sort_title)
);

-- 单卷（一本书）
CREATE TABLE book (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    series_id  INTEGER NOT NULL REFERENCES series (id) ON DELETE CASCADE,
    path       TEXT    NOT NULL UNIQUE,
    title      TEXT    NOT NULL DEFAULT '',
    volume     TEXT    NOT NULL DEFAULT '',
    size       INTEGER NOT NULL DEFAULT 0,
    mtime      INTEGER NOT NULL DEFAULT 0,
    format     TEXT    NOT NULL DEFAULT '',
    page_count INTEGER NOT NULL DEFAULT 0,
    pdf_mode   TEXT    NOT NULL DEFAULT '',
    added_at   INTEGER NOT NULL
);

-- 页索引缓存：PDF/压缩包的页偏移，避免重复解析
CREATE TABLE book_page (
    book_id INTEGER NOT NULL REFERENCES book (id) ON DELETE CASCADE,
    page_no INTEGER NOT NULL,
    offset  INTEGER NOT NULL DEFAULT 0,
    size    INTEGER NOT NULL DEFAULT 0,
    width   INTEGER NOT NULL DEFAULT 0,
    height  INTEGER NOT NULL DEFAULT 0,
    type    TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (book_id, page_no)
);

-- 阅读进度
CREATE TABLE progress (
    book_id    INTEGER PRIMARY KEY REFERENCES book (id) ON DELETE CASCADE,
    page       INTEGER NOT NULL DEFAULT 1,
    percent    REAL    NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL
);

-- 书签
CREATE TABLE bookmark (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id    INTEGER NOT NULL REFERENCES book (id) ON DELETE CASCADE,
    page       INTEGER NOT NULL,
    note       TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (book_id, page)
);

-- 标签
CREATE TABLE tag (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT    NOT NULL UNIQUE
);

CREATE TABLE book_tag (
    book_id INTEGER NOT NULL REFERENCES book (id) ON DELETE CASCADE,
    tag_id  INTEGER NOT NULL REFERENCES tag (id) ON DELETE CASCADE,
    PRIMARY KEY (book_id, tag_id)
);

-- 扫描任务
CREATE TABLE scan_job (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    library_id  INTEGER NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    status      TEXT    NOT NULL,
    total       INTEGER NOT NULL DEFAULT 0,
    done        INTEGER NOT NULL DEFAULT 0,
    current     TEXT    NOT NULL DEFAULT '',
    error       TEXT    NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    finished_at INTEGER
);

-- 键值设置
CREATE TABLE setting (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE INDEX idx_book_series ON book (series_id);
CREATE INDEX idx_book_added ON book (added_at DESC);
CREATE INDEX idx_series_library ON series (library_id);
CREATE INDEX idx_progress_updated ON progress (updated_at DESC);
CREATE INDEX idx_book_tag_tag ON book_tag (tag_id);
CREATE INDEX idx_scan_job_library ON scan_job (library_id, started_at DESC);
