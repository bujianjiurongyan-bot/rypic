package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Setting 读取设置项，不存在时返回空串。
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM setting WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("store: 读取设置失败: %w", err)
	}
	return v, nil
}

// SetSetting 写入设置项。
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO setting (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("store: 保存设置失败: %w", err)
	}
	return nil
}

// CreateScanJob 创建一个 running 状态的扫描任务。
func (s *Store) CreateScanJob(ctx context.Context, libraryID int64) (*ScanJob, error) {
	now := unix(time.Now())
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO scan_job (library_id, status, started_at) VALUES (?, ?, ?)`,
		libraryID, ScanStatusRunning, now)
	if err != nil {
		return nil, fmt.Errorf("store: 创建扫描任务失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("store: 读取扫描任务 ID 失败: %w", err)
	}
	return &ScanJob{ID: id, LibraryID: libraryID, Status: ScanStatusRunning,
		StartedAt: time.Unix(now, 0).UTC()}, nil
}

// UpdateScanJob 更新扫描任务的进度与当前文件。
func (s *Store) UpdateScanJob(ctx context.Context, j ScanJob) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_job SET status = ?, total = ?, done = ?, current = ?, error = ?, finished_at = ?
		WHERE id = ?`,
		j.Status, j.Total, j.Done, j.Current, j.Error, unixPtr(j.FinishedAt), j.ID)
	if err != nil {
		return fmt.Errorf("store: 更新扫描任务失败: %w", err)
	}
	return nil
}

// GetScanJob 按 ID 查询扫描任务。
func (s *Store) GetScanJob(ctx context.Context, id int64) (*ScanJob, error) {
	var (
		j          ScanJob
		startedAt  int64
		finishedAt sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, library_id, status, total, done, current, error, started_at, finished_at
		FROM scan_job WHERE id = ?`, id).
		Scan(&j.ID, &j.LibraryID, &j.Status, &j.Total, &j.Done, &j.Current, &j.Error,
			&startedAt, &finishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询扫描任务失败: %w", err)
	}
	j.StartedAt = ts(startedAt)
	if finishedAt.Valid {
		t := ts(finishedAt.Int64)
		j.FinishedAt = &t
	}
	return &j, nil
}

// LatestScanJob 返回某库最近一次扫描任务，没有则返回 ErrNotFound。
func (s *Store) LatestScanJob(ctx context.Context, libraryID int64) (*ScanJob, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM scan_job WHERE library_id = ? ORDER BY id DESC LIMIT 1`, libraryID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询扫描任务失败: %w", err)
	}
	return s.GetScanJob(ctx, id)
}

// MarkInterruptedScans 在启动时把上次未完成的任务标记为失败，避免状态悬挂。
func (s *Store) MarkInterruptedScans(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE scan_job SET status = ?, error = ?, finished_at = ?
		WHERE status = ?`,
		ScanStatusFailed, "应用重启导致任务中断", unix(time.Now()), ScanStatusRunning)
	if err != nil {
		return 0, fmt.Errorf("store: 清理中断任务失败: %w", err)
	}
	return res.RowsAffected()
}

// CountBooks 返回全部卷数，用于状态页与设置页统计。
func (s *Store) CountBooks(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM book`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: 统计卷数失败: %w", err)
	}
	return n, nil
}

// ReplaceScanFailures 用本次扫描的失败清单替换该库的旧记录。
// 扫描成功结束时调用一次；中途取消则保留上一轮的结果。
func (s *Store) ReplaceScanFailures(ctx context.Context, libraryID int64, items []ScanFailure) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM scan_failure WHERE library_id = ?`, libraryID); err != nil {
			return fmt.Errorf("store: 清理扫描问题失败: %w", err)
		}
		if len(items) == 0 {
			return nil
		}
		stmt, err := tx.PrepareContext(ctx,
			`INSERT INTO scan_failure (library_id, path, reason, created_at) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return fmt.Errorf("store: 准备写入扫描问题失败: %w", err)
		}
		defer func() { _ = stmt.Close() }()

		now := unix(time.Now())
		for _, it := range items {
			if _, err := stmt.ExecContext(ctx, libraryID, it.Path, it.Reason, now); err != nil {
				return fmt.Errorf("store: 写入扫描问题失败: %w", err)
			}
		}
		return nil
	})
}

// ListScanFailures 返回该库最近一次扫描的失败文件，最多 limit 条。
func (s *Store) ListScanFailures(ctx context.Context, libraryID int64, limit int) ([]ScanFailure, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT path, reason, created_at FROM scan_failure
		WHERE library_id = ? ORDER BY path LIMIT ?`, libraryID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: 查询扫描问题失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ScanFailure, 0, limit)
	for rows.Next() {
		var (
			it ScanFailure
			at int64
		)
		if err := rows.Scan(&it.Path, &it.Reason, &at); err != nil {
			return nil, fmt.Errorf("store: 读取扫描问题失败: %w", err)
		}
		it.CreatedAt = ts(at)
		out = append(out, it)
	}
	return out, rows.Err()
}

// CountScanFailures 返回该库最近一次扫描的失败文件总数。
func (s *Store) CountScanFailures(ctx context.Context, libraryID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM scan_failure WHERE library_id = ?`, libraryID).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: 统计扫描问题失败: %w", err)
	}
	return n, nil
}
