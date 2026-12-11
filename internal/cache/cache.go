// Package cache 管理封面与页图缓存：统计占用、按 LRU 清理、供设置页展示。
//
// 缓存全部位于 TRIM_PKGVAR 下，可随时删除重建；原始漫画目录不参与。
package cache

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// DefaultLimitBytes 是缓存上限，对应需求 5.4 的 512MB。
const DefaultLimitBytes int64 = 512 << 20

// Stats 是缓存占用情况。
type Stats struct {
	Bytes int64 `json:"bytes"`
	Files int   `json:"files"`
}

// Manager 管理若干缓存目录。
type Manager struct {
	dirs  []string
	limit int64
	tick  time.Duration
}

// New 创建管理器；limit <= 0 时使用默认上限。
func New(dirs []string, limit int64) *Manager {
	if limit <= 0 {
		limit = DefaultLimitBytes
	}
	return &Manager{dirs: dirs, limit: limit, tick: 10 * time.Minute}
}

// Limit 返回当前上限。
func (m *Manager) Limit() int64 { return m.limit }

// SetLimit 调整上限（可接设置项）。
func (m *Manager) SetLimit(limit int64) {
	if limit > 0 {
		m.limit = limit
	}
}

// WithTick 在测试中调整检查间隔。
func (m *Manager) WithTick(d time.Duration) *Manager {
	if d > 0 {
		m.tick = d
	}
	return m
}

// Usage 统计缓存占用。
func (m *Manager) Usage() (Stats, error) {
	var stats Stats
	for _, dir := range m.dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			stats.Bytes += info.Size()
			stats.Files++
			return nil
		})
		if err != nil {
			return stats, fmt.Errorf("cache: 统计占用失败: %w", err)
		}
	}
	return stats, nil
}

// Clear 清空所有缓存内容，但保留目录本身。
func (m *Manager) Clear() error {
	for _, dir := range m.dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("cache: 读取缓存目录失败: %w", err)
		}
		for _, e := range entries {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return fmt.Errorf("cache: 清理缓存失败: %w", err)
			}
		}
	}
	return nil
}

// entry 是 LRU 排序用的文件记录。
type entry struct {
	path string
	size int64
	mod  time.Time
}

// Enforce 按「最久未修改优先」淘汰，直到占用不超过上限。返回删除的字节数。
func (m *Manager) Enforce() (int64, error) {
	var (
		entries []entry
		total   int64
	)
	for _, dir := range m.dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			entries = append(entries, entry{path: path, size: info.Size(), mod: info.ModTime()})
			total += info.Size()
			return nil
		})
		if err != nil {
			return 0, fmt.Errorf("cache: 扫描缓存失败: %w", err)
		}
	}
	if total <= m.limit {
		return 0, nil
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].mod.Before(entries[j].mod) })
	var removed int64
	for _, e := range entries {
		if total <= m.limit {
			break
		}
		if err := os.Remove(e.path); err != nil {
			continue
		}
		total -= e.size
		removed += e.size
	}
	m.pruneEmptyDirs()
	return removed, nil
}

// pruneEmptyDirs 删掉淘汰后留下的空目录（只清理我们自己创建的层）。
func (m *Manager) pruneEmptyDirs() {
	for _, dir := range m.dirs {
		children, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, c := range children {
			if !c.IsDir() {
				continue
			}
			full := filepath.Join(dir, c.Name())
			if rest, err := os.ReadDir(full); err == nil && len(rest) == 0 {
				_ = os.Remove(full)
			}
		}
	}
}

// Run 周期性执行淘汰，直到 ctx 结束。
func (m *Manager) Run(ctx context.Context) {
	if _, err := m.Enforce(); err != nil {
		log.Printf("缓存清理失败: %v", err)
	}
	ticker := time.NewTicker(m.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			removed, err := m.Enforce()
			if err != nil {
				log.Printf("缓存清理失败: %v", err)
				continue
			}
			if removed > 0 {
				log.Printf("缓存超出上限，已淘汰 %.1f MB", float64(removed)/(1<<20))
			}
		}
	}
}
