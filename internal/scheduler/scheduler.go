// Package scheduler 负责「每日一次」的定时扫描（需求 FR-26）。
//
// 设计取舍：不做高频轮询。每 10 分钟醒一次，只有在
// 「已开启 + 到了设定小时 + 今天还没扫过」时才真正扫描。
package scheduler

import (
	"context"
	"fmt"
	"log"
	"time"

	"gitee.com/bujianjiurongyan/rypic/internal/scanner"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// SettingDailyScan 是「每日扫描」开关的键，值为 on / off。
const SettingDailyScan = "daily_scan"

// SettingDailyScanHour 是扫描小时（0–23，本地时区）。
const SettingDailyScanHour = "daily_scan_hour"

// DefaultHour 是默认扫描时间。
const DefaultHour = 3

// Scheduler 周期性检查是否需要扫描。
type Scheduler struct {
	st   *store.Store
	sc   *scanner.Scanner
	now  func() time.Time
	tick time.Duration
}

// New 创建调度器。
func New(st *store.Store, sc *scanner.Scanner) *Scheduler {
	return &Scheduler{st: st, sc: sc, now: time.Now, tick: 10 * time.Minute}
}

// WithClock 在测试中替换时间源与检查间隔。
func (s *Scheduler) WithClock(now func() time.Time, tick time.Duration) *Scheduler {
	s.now = now
	s.tick = tick
	return s
}

// Run 阻塞运行，直到 ctx 结束。
func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()

	// 启动后先检查一次：应用常在半夜重启，不能白等 10 分钟。
	s.CheckOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.CheckOnce(ctx)
		}
	}
}

// CheckOnce 对所有库检查一次，到期就扫描。
func (s *Scheduler) CheckOnce(ctx context.Context) {
	enabled, hour, err := s.config(ctx)
	if err != nil {
		log.Printf("定时扫描：读取设置失败: %v", err)
		return
	}
	if !enabled {
		return
	}

	libs, err := s.st.ListLibraries(ctx)
	if err != nil {
		log.Printf("定时扫描：读取库失败: %v", err)
		return
	}
	now := s.now()
	for _, lib := range libs {
		if !Due(lib, now, hour) {
			continue
		}
		log.Printf("定时扫描：开始扫描库 %s（%s）", lib.Name, lib.RootPath)
		res, err := s.sc.Scan(ctx, lib.ID, scanner.Options{})
		if err != nil {
			log.Printf("定时扫描：库 %d 失败: %v", lib.ID, err)
			continue
		}
		log.Printf("定时扫描：库 %d 完成，新增 %d，更新 %d，下架 %d",
			lib.ID, res.Added, res.Updated, res.Removed)
	}
}

// Due 判断某个库此刻是否需要定时扫描。
// 规则：到了设定小时之后，且最近一次扫描不是今天。
func Due(lib store.Library, now time.Time, hour int) bool {
	if now.Hour() < hour {
		return false
	}
	if lib.LastScanAt == nil {
		return true
	}
	last := lib.LastScanAt.In(now.Location())
	y1, m1, d1 := last.Date()
	y2, m2, d2 := now.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return false
	}
	return true
}

func (s *Scheduler) config(ctx context.Context) (bool, int, error) {
	v, err := s.st.Setting(ctx, SettingDailyScan)
	if err != nil {
		return false, 0, err
	}
	enabled := v == "on"

	hv, err := s.st.Setting(ctx, SettingDailyScanHour)
	if err != nil {
		return false, 0, err
	}
	hour := DefaultHour
	if hv != "" {
		var parsed int
		if _, scanErr := fmt.Sscanf(hv, "%d", &parsed); scanErr == nil && parsed >= 0 && parsed <= 23 {
			hour = parsed
		}
	}
	return enabled, hour, nil
}
