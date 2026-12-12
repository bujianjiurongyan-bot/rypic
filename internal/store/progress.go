package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SaveProgress 写入阅读进度；percent 为 0–1 的小数。
func (s *Store) SaveProgress(ctx context.Context, bookID int64, page int, percent float64) error {
	if page < 1 {
		page = 1
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 1 {
		percent = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO progress (book_id, page, percent, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (book_id) DO UPDATE SET
			page = excluded.page, percent = excluded.percent, updated_at = excluded.updated_at`,
		bookID, page, percent, unix(time.Now()))
	if err != nil {
		return fmt.Errorf("store: 保存进度失败: %w", err)
	}
	// 读到最后一页等价于读完：若这是该系列最后一卷未读完的书，就把它归档。
	// 归档只是隐藏记录，失败也不该影响阅读进度保存。
	if percent >= 0.99 {
		_, _ = s.archiveSeriesIfAllRead(ctx, bookID)
	}
	return nil
}

// archiveSeriesIfAllRead 在系列的全部卷都读完后把系列从书架移出（hidden=1）。
// 单卷系列因此会在标为已读的瞬间归档；多卷系列要等最后一卷也读完。
// 收藏过的系列不归档：收藏就是「留着」的意思，读完也该留在书架上。
// 返回是否真的归档了，方便调用方给出准确提示。
func (s *Store) archiveSeriesIfAllRead(ctx context.Context, bookID int64) (bool, error) {
	var (
		seriesID int64
		favorite bool
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT s.id, s.favorite FROM book b JOIN series s ON s.id = b.series_id WHERE b.id = ?`,
		bookID).Scan(&seriesID, &favorite)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: 查询卷所属系列失败: %w", err)
	}
	if favorite {
		return false, nil
	}
	var unread int
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM book b
		LEFT JOIN progress p ON p.book_id = b.id
		WHERE b.series_id = ? AND COALESCE(p.percent, 0) < 0.99`, seriesID).Scan(&unread)
	if err != nil {
		return false, fmt.Errorf("store: 统计未读卷失败: %w", err)
	}
	if unread > 0 {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE series SET hidden = 1, updated_at = ? WHERE id = ? AND hidden = 0`,
		unix(time.Now()), seriesID)
	if err != nil {
		return false, fmt.Errorf("store: 归档系列失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, nil
	}
	return n > 0, nil
}

// SetBookRead 把整卷标记为已读（进度置为最后一页、100%）或未读（清除进度）。
// 「已读」复用进度表表达：percent >= 0.99 视为读完，翻到最后一页会自动满足。
func (s *Store) SetBookRead(ctx context.Context, bookID int64, read bool) error {
	if !read {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM progress WHERE book_id = ?`, bookID); err != nil {
			return fmt.Errorf("store: 清除进度失败: %w", err)
		}
		// 本来就没进度时也要确认这本书存在，避免把不存在的 ID 当成功。
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT 1 FROM book WHERE id = ?`, bookID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: 查询卷失败: %w", err)
		}
		return nil
	}

	var pageCount int
	err := s.db.QueryRowContext(ctx, `SELECT page_count FROM book WHERE id = ?`, bookID).Scan(&pageCount)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("store: 查询卷失败: %w", err)
	}
	if pageCount < 1 {
		pageCount = 1
	}
	return s.SaveProgress(ctx, bookID, pageCount, 1)
}

// GetProgress 读取某本书的进度，未读时返回 ErrNotFound。
func (s *Store) GetProgress(ctx context.Context, bookID int64) (*Progress, error) {
	var (
		p  Progress
		at int64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT book_id, page, percent, updated_at FROM progress WHERE book_id = ?`, bookID).
		Scan(&p.BookID, &p.Page, &p.Percent, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 读取进度失败: %w", err)
	}
	p.UpdatedAt = ts(at)
	return &p, nil
}

// ListContinueReading 返回最近在读的书，用于书架「继续阅读」。
func (s *Store) ListContinueReading(ctx context.Context, limit int) ([]ContinueReading, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.id, b.title, s.id, s.title, p.page, p.percent, p.updated_at
		FROM progress p
		JOIN book b ON b.id = p.book_id
		JOIN series s ON s.id = b.series_id
		WHERE p.percent < 0.99
		ORDER BY p.updated_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: 查询继续阅读失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ContinueReading
	for rows.Next() {
		var (
			item ContinueReading
			at   int64
		)
		if err := rows.Scan(&item.BookID, &item.BookTitle, &item.SeriesID, &item.SeriesTitle,
			&item.Page, &item.Percent, &at); err != nil {
			return nil, fmt.Errorf("store: 读取继续阅读失败: %w", err)
		}
		item.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// AddBookmark 添加书签，同一页已存在时返回 ErrDuplicate。
func (s *Store) AddBookmark(ctx context.Context, bookID int64, page int, note string) (*Bookmark, error) {
	now := unix(time.Now())
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO bookmark (book_id, page, note, created_at) VALUES (?, ?, ?, ?)`,
		bookID, page, note, now)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicate
		}
		return nil, fmt.Errorf("store: 添加书签失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("store: 读取书签 ID 失败: %w", err)
	}
	return &Bookmark{ID: id, BookID: bookID, Page: page, Note: note,
		CreatedAt: time.Unix(now, 0).UTC()}, nil
}

// ListBookmarks 返回某本书的书签，按页序。
func (s *Store) ListBookmarks(ctx context.Context, bookID int64) ([]Bookmark, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, book_id, page, note, created_at FROM bookmark WHERE book_id = ? ORDER BY page`, bookID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询书签失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Bookmark
	for rows.Next() {
		var (
			b         Bookmark
			createdAt int64
		)
		if err := rows.Scan(&b.ID, &b.BookID, &b.Page, &b.Note, &createdAt); err != nil {
			return nil, fmt.Errorf("store: 读取书签失败: %w", err)
		}
		b.CreatedAt = ts(createdAt)
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteBookmark 删除书签。
func (s *Store) DeleteBookmark(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM bookmark WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: 删除书签失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: 删除书签失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
