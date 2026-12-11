package scheduler

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/scanner"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

func TestDue(t *testing.T) {
	loc := time.Local
	base := time.Date(2026, 12, 12, 3, 0, 0, 0, loc)
	yesterday := base.Add(-24 * time.Hour)

	cases := []struct {
		name string
		lib  store.Library
		now  time.Time
		hour int
		want bool
	}{
		{"未到设定小时", store.Library{}, time.Date(2026, 12, 12, 2, 59, 0, 0, loc), 3, false},
		{"从未扫描", store.Library{}, base, 3, true},
		{"今天已经扫过", store.Library{LastScanAt: &base}, base.Add(time.Hour), 3, false},
		{"昨天扫过", store.Library{LastScanAt: &yesterday}, base, 3, true},
		{"跨天但早上 8 点", store.Library{LastScanAt: &yesterday}, time.Date(2026, 12, 12, 8, 0, 0, 0, loc), 3, true},
	}
	for _, c := range cases {
		if got := Due(c.lib, c.now, c.hour); got != c.want {
			t.Errorf("%s: Due = %v，期望 %v", c.name, got, c.want)
		}
	}
}

func TestCheckOnceRespectsSetting(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.pdf"), []byte("%PDF-1.7\n"), 0o644); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}

	st, err := store.OpenInDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	lib, err := st.CreateLibrary(ctx, "漫画", root)
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}

	s := New(st, scanner.New(st)).WithClock(func() time.Time {
		return time.Date(2026, 12, 12, 4, 0, 0, 0, time.Local)
	}, time.Minute)

	// 未开启：不应扫描。
	if err := st.SetSetting(ctx, SettingDailyScan, "off"); err != nil {
		t.Fatalf("写入设置失败: %v", err)
	}
	s.CheckOnce(ctx)
	if got, _ := st.GetLibrary(ctx, lib.ID); got.LastScanAt != nil {
		t.Fatal("关闭状态下不应扫描")
	}

	// 开启：应扫描并记录时间。
	if err := st.SetSetting(ctx, SettingDailyScan, "on"); err != nil {
		t.Fatalf("写入设置失败: %v", err)
	}
	if err := st.SetSetting(ctx, SettingDailyScanHour, "3"); err != nil {
		t.Fatalf("写入设置失败: %v", err)
	}
	s.CheckOnce(ctx)
	got, err := st.GetLibrary(ctx, lib.ID)
	if err != nil {
		t.Fatalf("读取库失败: %v", err)
	}
	if got.LastScanAt == nil {
		t.Fatal("开启后应执行扫描")
	}

	// 同一天再检查：不应重复扫描。
	before := *got.LastScanAt
	s.CheckOnce(ctx)
	if after, _ := st.GetLibrary(ctx, lib.ID); !after.LastScanAt.Equal(before) {
		t.Fatal("同一天不应重复扫描")
	}
}
