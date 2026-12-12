package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound 表示记录不存在。
var ErrNotFound = errors.New("store: 记录不存在")

// CreateLibrary 新增一个库根目录；同名路径已存在时返回 ErrDuplicate。
func (s *Store) CreateLibrary(ctx context.Context, name, rootPath string) (*Library, error) {
	now := unix(time.Now())
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO library (name, root_path, created_at) VALUES (?, ?, ?)`,
		name, rootPath, now)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicate
		}
		return nil, fmt.Errorf("store: 新增库目录失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("store: 读取库目录 ID 失败: %w", err)
	}
	return &Library{ID: id, Name: name, RootPath: rootPath, CreatedAt: time.Unix(now, 0).UTC()}, nil
}

// ErrDuplicate 表示唯一约束冲突（例如重复的库路径）。
var ErrDuplicate = errors.New("store: 记录已存在")

// ListLibraries 返回全部库目录，按创建顺序。
func (s *Store) ListLibraries(ctx context.Context) ([]Library, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, root_path, created_at, last_scan_at FROM library ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("store: 查询库目录失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Library
	for rows.Next() {
		var (
			l         Library
			createdAt int64
			lastAt    sql.NullInt64
		)
		if err := rows.Scan(&l.ID, &l.Name, &l.RootPath, &createdAt, &lastAt); err != nil {
			return nil, fmt.Errorf("store: 读取库目录失败: %w", err)
		}
		l.CreatedAt = ts(createdAt)
		if lastAt.Valid {
			t := ts(lastAt.Int64)
			l.LastScanAt = &t
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// GetLibrary 按 ID 查询库目录。
func (s *Store) GetLibrary(ctx context.Context, id int64) (*Library, error) {
	var (
		l         Library
		createdAt int64
		lastAt    sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, root_path, created_at, last_scan_at FROM library WHERE id = ?`, id).
		Scan(&l.ID, &l.Name, &l.RootPath, &createdAt, &lastAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询库目录失败: %w", err)
	}
	l.CreatedAt = ts(createdAt)
	if lastAt.Valid {
		t := ts(lastAt.Int64)
		l.LastScanAt = &t
	}
	return &l, nil
}

// DeleteLibrary 删除库目录，级联清理系列与卷；阅读进度随之删除。
func (s *Store) DeleteLibrary(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM library WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: 删除库目录失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: 删除库目录失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchLibraryScanned 记录该库最近一次扫描完成时间。
func (s *Store) TouchLibraryScanned(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE library SET last_scan_at = ? WHERE id = ?`, unix(at), id)
	if err != nil {
		return fmt.Errorf("store: 更新扫描时间失败: %w", err)
	}
	return nil
}

// UpdateLibraryName 重命名库目录；只改记录里的名字，不动磁盘目录。
func (s *Store) UpdateLibraryName(ctx context.Context, id int64, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE library SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return fmt.Errorf("store: 重命名库目录失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: 重命名库目录失败: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
