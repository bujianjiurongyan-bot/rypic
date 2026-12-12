package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/naming"
)

// UpsertSeries 按 (库, 归一化标题) 归并系列，已存在则更新标题与作者。
func (s *Store) UpsertSeries(ctx context.Context, libraryID int64, title, sortTitle, writer string) (*Series, error) {
	now := unix(time.Now())
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO series (library_id, title, sort_title, sort_key, writer, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (library_id, sort_title) DO UPDATE SET
			title      = excluded.title,
			sort_key   = excluded.sort_key,
			writer     = CASE WHEN excluded.writer <> '' THEN excluded.writer ELSE series.writer END,
			updated_at = excluded.updated_at
		RETURNING id`,
		libraryID, title, sortTitle, naming.SortKey(title), writer, now, now).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("store: 写入系列失败: %w", err)
	}
	return s.GetSeries(ctx, id)
}

// backfillSortKeys 给旧数据补上拼音排序键：sort_key 是后续版本新增的列，
// 升级前的系列读出来是空串，这里一次性补齐（数量通常很小）。
func (s *Store) backfillSortKeys(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title FROM series WHERE sort_key = ''`)
	if err != nil {
		return fmt.Errorf("store: 查询待补排序键失败: %w", err)
	}
	type pending struct {
		id    int64
		title string
	}
	var items []pending
	for rows.Next() {
		var it pending
		if err := rows.Scan(&it.id, &it.title); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store: 读取待补排序键失败: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("store: 读取待补排序键失败: %w", err)
	}
	if len(items) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: 补排序键失败: %w", err)
	}
	for _, it := range items {
		if _, err := tx.ExecContext(ctx,
			`UPDATE series SET sort_key = ? WHERE id = ?`, naming.SortKey(it.title), it.id); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: 补排序键失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: 补排序键失败: %w", err)
	}
	return nil
}

// GetSeries 按 ID 查询系列。
func (s *Store) GetSeries(ctx context.Context, id int64) (*Series, error) {
	var (
		item                 Series
		coverID              sql.NullInt64
		favorite             int
		createdAt, updatedAt int64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, library_id, title, sort_title, writer, cover_book_id, favorite, created_at, updated_at
		FROM series WHERE id = ?`, id).
		Scan(&item.ID, &item.LibraryID, &item.Title, &item.SortTitle, &item.Writer, &coverID,
			&favorite, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询系列失败: %w", err)
	}
	item.CreatedAt, item.UpdatedAt = ts(createdAt), ts(updatedAt)
	item.Favorite = favorite != 0
	if coverID.Valid {
		item.CoverBookID = &coverID.Int64
	}
	return &item, nil
}

// SetSeriesFavorite 设置系列是否收藏；只改标记，不动原始文件。
func (s *Store) SetSeriesFavorite(ctx context.Context, id int64, favorite bool) error {
	flag := 0
	if favorite {
		flag = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE series SET favorite = ?, updated_at = ? WHERE id = ?`, flag, unix(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: 更新收藏失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: 更新收藏失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SeriesSummary 是书架一行：系列信息 + 卷数与整体进度。
type SeriesSummary struct {
	Series
	BookCount     int
	ReadBookCount int
	LastReadAt    *time.Time
	// LibraryName 用于多库时在书架上区分同名系列。
	LibraryName string
}

// ListSeries 返回书架列表，按最近活动倒序。
func (s *Store) ListSeries(ctx context.Context, libraryID int64, limit, offset int) ([]SeriesSummary, error) {
	if limit <= 0 {
		limit = 60
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.library_id, s.title, s.sort_title, s.writer,
		       COALESCE(s.cover_book_id,
		                (SELECT b2.id FROM book b2 WHERE b2.series_id = s.id
		                 ORDER BY b2.volume, b2.id LIMIT 1)) AS cover_id,
		       s.created_at, s.updated_at,
		       COUNT(b.id) AS book_count,
		       COALESCE(SUM(CASE WHEN p.book_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS read_count,
		       MAX(p.updated_at) AS last_read_at
		FROM series s
		LEFT JOIN book b ON b.series_id = s.id
		LEFT JOIN progress p ON p.book_id = b.id
		WHERE (? = 0 OR s.library_id = ?)
		GROUP BY s.id
		ORDER BY COALESCE(MAX(p.updated_at), s.updated_at) DESC, s.id DESC
		LIMIT ? OFFSET ?`,
		libraryID, libraryID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("store: 查询书架失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SeriesSummary
	for rows.Next() {
		var (
			item                 SeriesSummary
			coverID              sql.NullInt64
			lastAt               sql.NullInt64
			createdAt, updatedAt int64
		)
		if err := rows.Scan(&item.ID, &item.LibraryID, &item.Title, &item.SortTitle, &item.Writer,
			&coverID, &createdAt, &updatedAt,
			&item.BookCount, &item.ReadBookCount, &lastAt); err != nil {
			return nil, fmt.Errorf("store: 读取书架失败: %w", err)
		}
		item.CreatedAt, item.UpdatedAt = ts(createdAt), ts(updatedAt)
		if coverID.Valid {
			item.CoverBookID = &coverID.Int64
		}
		if lastAt.Valid {
			t := ts(lastAt.Int64)
			item.LastReadAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ShelfQuery 是书架的查询条件。
type ShelfQuery struct {
	LibraryID int64
	Keyword   string
	Sort      string // recent（默认）/ title / added
	OnlyFav   bool   // 只看收藏
	Limit     int
	Offset    int
}

// ListShelf 按条件分页查询书架，同时返回符合条件的总数。
func (s *Store) ListShelf(ctx context.Context, q ShelfQuery) ([]SeriesSummary, int, error) {
	limit := q.Limit
	if limit <= 0 || limit > 120 {
		limit = 60
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	order := "COALESCE(MAX(p.updated_at), s.updated_at) DESC, s.id DESC"
	switch q.Sort {
	case "title":
		// 按拼音排序键排，汉字多的标题才不会乱序；sort_title 仍负责归并。
		order = "CASE WHEN s.sort_key = '' THEN s.sort_title ELSE s.sort_key END ASC, s.id ASC"
	case "added":
		order = "s.created_at DESC, s.id DESC"
	}

	where := "WHERE (? = 0 OR s.library_id = ?) AND s.hidden = 0"
	args := []any{q.LibraryID, q.LibraryID}
	if q.OnlyFav {
		where += " AND s.favorite = 1"
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		// 标题按归一化结果匹配（全角转半角、小写），作者按小写匹配。
		where += " AND (s.sort_title LIKE ? OR LOWER(s.writer) LIKE ?)"
		like := "%" + naming.Normalize(kw) + "%"
		args = append(args, like, like)
	}

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM series s "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: 统计书架失败: %w", err)
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.library_id, s.title, s.sort_title, s.writer,
		       COALESCE(s.cover_book_id,
		                (SELECT b2.id FROM book b2 WHERE b2.series_id = s.id
		                 ORDER BY b2.volume, b2.id LIMIT 1)) AS cover_id,
		       s.created_at, s.updated_at, s.favorite,
		       COUNT(b.id) AS book_count,
		       COALESCE(SUM(CASE WHEN p.percent >= 0.99 THEN 1 ELSE 0 END), 0) AS read_count,
		       MAX(p.updated_at) AS last_read_at,
		       COALESCE(l.name, '') AS library_name
		FROM series s
		LEFT JOIN library l ON l.id = s.library_id
		LEFT JOIN book b ON b.series_id = s.id
		LEFT JOIN progress p ON p.book_id = b.id
		`+where+`
		GROUP BY s.id
		ORDER BY `+order+`
		LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: 查询书架失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SeriesSummary
	for rows.Next() {
		var (
			item                 SeriesSummary
			coverID              sql.NullInt64
			lastAt               sql.NullInt64
			favorite             int
			createdAt, updatedAt int64
		)
		if err := rows.Scan(&item.ID, &item.LibraryID, &item.Title, &item.SortTitle, &item.Writer,
			&coverID, &createdAt, &updatedAt, &favorite,
			&item.BookCount, &item.ReadBookCount, &lastAt, &item.LibraryName); err != nil {
			return nil, 0, fmt.Errorf("store: 读取书架失败: %w", err)
		}
		item.CreatedAt, item.UpdatedAt = ts(createdAt), ts(updatedAt)
		item.Favorite = favorite != 0
		if coverID.Valid {
			item.CoverBookID = &coverID.Int64
		}
		if lastAt.Valid {
			t := ts(lastAt.Int64)
			item.LastReadAt = &t
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

// CountSeries 返回库内可见系列数，用于书架分页。
func (s *Store) CountSeries(ctx context.Context, libraryID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM series WHERE (? = 0 OR library_id = ?) AND hidden = 0`,
		libraryID, libraryID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: 统计系列失败: %w", err)
	}
	return n, nil
}

// HideSeries 设置系列是否从书架移除（只改记录，不碰原始文件）。
func (s *Store) HideSeries(ctx context.Context, id int64, hidden bool) error {
	v := 0
	if hidden {
		v = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE series SET hidden = ?, updated_at = ? WHERE id = ?`, v, unix(time.Now()), id)
	if err != nil {
		return fmt.Errorf("store: 更新系列状态失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: 更新系列状态失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListHiddenSeries 返回已从书架移除的系列，供设置页恢复。
func (s *Store) ListHiddenSeries(ctx context.Context, libraryID int64) ([]Series, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, library_id, title, sort_title, writer, cover_book_id, created_at, updated_at
		FROM series
		WHERE hidden = 1 AND (? = 0 OR library_id = ?)
		ORDER BY updated_at DESC`, libraryID, libraryID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询隐藏系列失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Series
	for rows.Next() {
		var (
			item                 Series
			coverID              sql.NullInt64
			createdAt, updatedAt int64
		)
		if err := rows.Scan(&item.ID, &item.LibraryID, &item.Title, &item.SortTitle, &item.Writer,
			&coverID, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("store: 读取隐藏系列失败: %w", err)
		}
		item.CreatedAt, item.UpdatedAt = ts(createdAt), ts(updatedAt)
		if coverID.Valid {
			item.CoverBookID = &coverID.Int64
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpsertBook 以路径为唯一键写入或更新一卷，返回最终记录。
func (s *Store) UpsertBook(ctx context.Context, in Book) (*Book, error) {
	now := unix(time.Now())
	if in.AddedAt.IsZero() {
		in.AddedAt = time.Unix(now, 0).UTC()
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO book (series_id, path, title, volume, size, mtime, format, page_count, pdf_mode, added_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (path) DO UPDATE SET
			series_id  = excluded.series_id,
			title      = CASE WHEN excluded.title <> '' THEN excluded.title ELSE book.title END,
			volume     = CASE WHEN excluded.volume <> '' THEN excluded.volume ELSE book.volume END,
			size       = excluded.size,
			mtime      = excluded.mtime,
			format     = excluded.format,
			page_count = excluded.page_count,
			pdf_mode   = excluded.pdf_mode
		RETURNING id`,
		in.SeriesID, in.Path, in.Title, in.Volume, in.Size, in.Mtime, in.Format,
		in.PageCount, in.PDFMode, unix(in.AddedAt)).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("store: 写入卷失败: %w", err)
	}
	return s.GetBook(ctx, id)
}

// GetBook 按 ID 查询一卷。
func (s *Store) GetBook(ctx context.Context, id int64) (*Book, error) {
	var (
		b       Book
		addedAt int64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, series_id, path, title, volume, size, mtime, format, page_count, pdf_mode, added_at
		FROM book WHERE id = ?`, id).
		Scan(&b.ID, &b.SeriesID, &b.Path, &b.Title, &b.Volume, &b.Size, &b.Mtime,
			&b.Format, &b.PageCount, &b.PDFMode, &addedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询卷失败: %w", err)
	}
	b.AddedAt = ts(addedAt)
	return &b, nil
}

// GetBookByPath 按路径查询一卷，扫描时用于判断是否已存在。
func (s *Store) GetBookByPath(ctx context.Context, path string) (*Book, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM book WHERE path = ?`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询卷失败: %w", err)
	}
	return s.GetBook(ctx, id)
}

// ListBooksBySeries 返回系列下的卷，按卷号自然序。
func (s *Store) ListBooksBySeries(ctx context.Context, seriesID int64) ([]Book, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, series_id, path, title, volume, size, mtime, format, page_count, pdf_mode, added_at
		FROM book WHERE series_id = ? ORDER BY volume, id`, seriesID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询卷列表失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Book
	for rows.Next() {
		var (
			b       Book
			addedAt int64
		)
		if err := rows.Scan(&b.ID, &b.SeriesID, &b.Path, &b.Title, &b.Volume, &b.Size, &b.Mtime,
			&b.Format, &b.PageCount, &b.PDFMode, &addedAt); err != nil {
			return nil, fmt.Errorf("store: 读取卷失败: %w", err)
		}
		b.AddedAt = ts(addedAt)
		out = append(out, b)
	}
	return out, rows.Err()
}

// BookWithProgress 是系列详情页的一行：卷信息 + 阅读进度。
type BookWithProgress struct {
	Book
	Page    int
	Percent float64
	Read    bool
}

// BookRef 是库内一本书的最小标识，用于扫描后核对文件是否仍存在。
type BookRef struct {
	ID   int64
	Path string
}

// ListBookRefs 返回库内全部卷的 ID 与路径。
func (s *Store) ListBookRefs(ctx context.Context, libraryID int64) ([]BookRef, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.id, b.path
		FROM book b
		JOIN series s ON s.id = b.series_id
		WHERE s.library_id = ?`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询卷路径失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []BookRef
	for rows.Next() {
		var r BookRef
		if err := rows.Scan(&r.ID, &r.Path); err != nil {
			return nil, fmt.Errorf("store: 读取卷路径失败: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteBooks 批量删除卷（页索引、进度、书签随外键级联删除）。
func (s *Store) DeleteBooks(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	deleted := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `DELETE FROM book WHERE id = ?`)
		if err != nil {
			return fmt.Errorf("store: 准备删除卷失败: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, id := range ids {
			res, err := stmt.ExecContext(ctx, id)
			if err != nil {
				return fmt.Errorf("store: 删除卷失败: %w", err)
			}
			if n, err := res.RowsAffected(); err == nil {
				deleted += int(n)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// DeleteEmptySeries 清理没有任何卷的系列。
// SQLite 不支持带 DELETE 的 CTE，这里用 DELETE ... RETURNING 直接统计行数。
func (s *Store) DeleteEmptySeries(ctx context.Context, libraryID int64) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
		DELETE FROM series
		WHERE library_id = ?
		  AND NOT EXISTS (SELECT 1 FROM book b WHERE b.series_id = series.id)
		RETURNING id`, libraryID)
	if err != nil {
		return 0, fmt.Errorf("store: 清理空系列失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	n := 0
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return n, fmt.Errorf("store: 清理空系列失败: %w", err)
		}
		n++
	}
	return n, rows.Err()
}

// ListBooksWithProgress 返回系列下的卷与各自进度，按卷号排序。
func (s *Store) ListBooksWithProgress(ctx context.Context, seriesID int64) ([]BookWithProgress, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.id, b.series_id, b.path, b.title, b.volume, b.size, b.mtime,
		       b.format, b.page_count, b.pdf_mode, b.added_at,
		       COALESCE(p.page, 0), COALESCE(p.percent, 0)
		FROM book b
		LEFT JOIN progress p ON p.book_id = b.id
		WHERE b.series_id = ?
		ORDER BY b.volume, b.id`, seriesID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询卷进度失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []BookWithProgress
	for rows.Next() {
		var (
			item    BookWithProgress
			addedAt int64
		)
		if err := rows.Scan(&item.ID, &item.SeriesID, &item.Path, &item.Title, &item.Volume,
			&item.Size, &item.Mtime, &item.Format, &item.PageCount, &item.PDFMode, &addedAt,
			&item.Page, &item.Percent); err != nil {
			return nil, fmt.Errorf("store: 读取卷进度失败: %w", err)
		}
		item.AddedAt = ts(addedAt)
		item.Read = item.Page > 0
		out = append(out, item)
	}
	return out, rows.Err()
}

// ReplacePages 覆盖写入某本书的页索引，供扫描/探测后落库。
func (s *Store) ReplacePages(ctx context.Context, bookID int64, pages []Page) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM book_page WHERE book_id = ?`, bookID); err != nil {
			return fmt.Errorf("store: 清理页索引失败: %w", err)
		}
		if len(pages) == 0 {
			return nil
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO book_page (book_id, page_no, offset, size, width, height, type)
			VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return fmt.Errorf("store: 准备页索引写入失败: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, p := range pages {
			if _, err := stmt.ExecContext(ctx, bookID, p.PageNo, p.Offset, p.Size, p.Width, p.Height, p.Type); err != nil {
				return fmt.Errorf("store: 写入页索引失败: %w", err)
			}
		}
		return nil
	})
}

// ListPages 返回某本书的页索引，按页序。
func (s *Store) ListPages(ctx context.Context, bookID int64) ([]Page, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT book_id, page_no, offset, size, width, height, type
		FROM book_page WHERE book_id = ? ORDER BY page_no`, bookID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询页索引失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Page
	for rows.Next() {
		var p Page
		if err := rows.Scan(&p.BookID, &p.PageNo, &p.Offset, &p.Size, &p.Width, &p.Height, &p.Type); err != nil {
			return nil, fmt.Errorf("store: 读取页索引失败: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// isUniqueViolation 判断是否为唯一约束冲突。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed (2067)")
}
