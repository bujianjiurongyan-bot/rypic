package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, path string, size int, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("设置时间失败: %v", err)
	}
}

func TestUsageAndClear(t *testing.T) {
	base := t.TempDir()
	a := filepath.Join(base, "covers")
	b := filepath.Join(base, "pages", "1")
	now := time.Now()
	writeFile(t, filepath.Join(a, "1.cover"), 100, now)
	writeFile(t, filepath.Join(b, "1.page"), 200, now)

	m := New([]string{filepath.Join(base, "covers"), filepath.Join(base, "pages")}, DefaultLimitBytes)
	stats, err := m.Usage()
	if err != nil {
		t.Fatalf("统计失败: %v", err)
	}
	if stats.Bytes != 300 || stats.Files != 2 {
		t.Fatalf("占用 = %+v，期望 300 字节 / 2 个文件", stats)
	}

	if err := m.Clear(); err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if stats, _ := m.Usage(); stats.Files != 0 {
		t.Fatalf("清理后仍有 %d 个文件", stats.Files)
	}
	// 目录本身应保留，避免后续写入报错。
	if _, err := os.Stat(a); err != nil {
		t.Fatalf("缓存目录被删掉了: %v", err)
	}
}

func TestEnforceLRU(t *testing.T) {
	base := t.TempDir()
	covers := filepath.Join(base, "covers")
	now := time.Now()
	writeFile(t, filepath.Join(covers, "old.cover"), 1000, now.Add(-3*time.Hour))
	writeFile(t, filepath.Join(covers, "mid.cover"), 1000, now.Add(-2*time.Hour))
	writeFile(t, filepath.Join(covers, "new.cover"), 1000, now)

	m := New([]string{covers}, 1500)
	removed, err := m.Enforce()
	if err != nil {
		t.Fatalf("淘汰失败: %v", err)
	}
	if removed != 2000 {
		t.Fatalf("淘汰字节 = %d，期望 2000", removed)
	}
	if _, err := os.Stat(filepath.Join(covers, "new.cover")); err != nil {
		t.Fatal("最新的文件不应被删除")
	}
	for _, name := range []string{"old.cover", "mid.cover"} {
		if _, err := os.Stat(filepath.Join(covers, name)); err == nil {
			t.Fatalf("%s 应被淘汰", name)
		}
	}

	// 未超限时不该动任何文件。
	m2 := New([]string{covers}, 10<<20)
	if removed, err := m2.Enforce(); err != nil || removed != 0 {
		t.Fatalf("未超限不应淘汰: %d, %v", removed, err)
	}
}
