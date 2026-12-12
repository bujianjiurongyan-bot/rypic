// Package store 负责 SQLite 持久化：打开连接、版本化迁移与各表读写。
//
// 数据目录由调用方传入（通常是 TRIM_PKGVAR），库内只存索引与进度，
// 不复制、不改动原始漫画文件。
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go 驱动，保证 CGO_ENABLED=0 也能交叉编译
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// FileName 是数据库文件名，位于数据目录下。
const FileName = "rypic.db"

// Store 是数据库句柄的封装。
type Store struct {
	db   *sql.DB
	path string
}

// Open 打开（必要时创建）数据库并执行迁移。
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("store: 数据库路径为空")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("store: 创建数据目录失败: %w", err)
		}
	}

	// WAL 让读取不被扫描写入阻塞；foreign_keys 必须逐连接开启。
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(ON)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: 打开数据库失败: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(time.Hour)

	s := &Store{db: db, path: path}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: 连接数据库失败: %w", err)
	}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	// 新增的拼音排序键对存量系列是空的，启动时补一次。
	if err := s.backfillSortKeys(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// OpenInDataDir 在数据目录下打开默认数据库文件。
func OpenInDataDir(dataDir string) (*Store, error) {
	return Open(filepath.Join(dataDir, FileName))
}

// Path 返回数据库文件路径。
func (s *Store) Path() string { return s.path }

// Close 关闭数据库。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// SchemaVersion 返回当前数据库的结构版本。
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("store: 读取结构版本失败: %w", err)
	}
	return v, nil
}

// migrate 按文件名顺序执行尚未应用的迁移，版本记录在 PRAGMA user_version。
func (s *Store) migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return fmt.Errorf("store: 读取迁移脚本失败: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	current, err := s.SchemaVersion(ctx)
	if err != nil {
		return err
	}

	for _, name := range names {
		version, err := migrationVersion(name)
		if err != nil {
			return err
		}
		if version <= current {
			continue
		}
		ddl, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("store: 读取迁移 %s 失败: %w", name, err)
		}
		if err := s.applyMigration(ctx, version, string(ddl)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int, ddl string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: 开始迁移事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("store: 执行迁移 v%d 失败: %w", version, err)
	}
	// PRAGMA 不支持参数占位符，version 来自文件名解析出的整数，无注入风险。
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return fmt.Errorf("store: 记录迁移版本失败: %w", err)
	}
	return tx.Commit()
}

// migrationVersion 从 "0001_init.sql" 这样的文件名解析版本号。
func migrationVersion(name string) (int, error) {
	base, _, ok := strings.Cut(name, "_")
	if !ok {
		return 0, fmt.Errorf("store: 迁移文件名缺少序号: %s", name)
	}
	v, err := strconv.Atoi(base)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("store: 迁移文件名序号无效: %s", name)
	}
	return v, nil
}

// withTx 在事务中执行 fn，出错自动回滚。
func (s *Store) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: 开始事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func unix(t time.Time) int64 { return t.UTC().Unix() }

// ts 把库内存储的 Unix 秒还原为 UTC 时间。
func ts(v int64) time.Time { return time.Unix(v, 0).UTC() }

// unixPtr 把可空时间转成可空 Unix 秒。
func unixPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := unix(*t)
	return &v
}
