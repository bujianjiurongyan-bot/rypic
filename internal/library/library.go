// Package library 负责「授权目录」的解析与库根目录管理。
//
// 安全约定（需求 FR-11）：应用对漫画目录只读。本包只提供打开文件与遍历目录，
// 不提供任何创建、改名、删除原始文件的入口；写入只发生在 TRIM_PKGVAR。
package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// EnvAuthorizedPaths 是飞牛注入授权目录的环境变量名。
const EnvAuthorizedPaths = "TRIM_DATA_ACCESSIBLE_PATHS"

var (
	// ErrNotAllowed 表示路径不在任何授权目录内。
	ErrNotAllowed = errors.New("library: 路径未授权")
	// ErrNotDirectory 表示路径存在但不是目录。
	ErrNotDirectory = errors.New("library: 路径不是目录")
	// ErrInvalidPath 表示路径为空、非绝对路径或不存在。
	ErrInvalidPath = errors.New("library: 路径无效")
	// ErrInvalidName 表示库名称为空。
	ErrInvalidName = errors.New("library: 库名称不能为空")
)

// ParseAuthorized 解析授权目录列表。
//
// 飞牛真机上的实际格式尚未确认，这里同时兼容 JSON 数组、换行、分号与冒号分隔，
// 统一做去空、去重、转绝对路径的规范化。
func ParseAuthorized(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	var items []string
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			// 不是合法 JSON 时退回分隔符解析，避免整个列表丢失。
			items = nil
		}
	}
	if items == nil {
		// 逐行处理，再按当前系统的列表分隔符切分（Linux 为 ':'，Windows 为 ';'），
		// 这样既支持换行列表，也不会把 Windows 盘符里的冒号切断。
		for _, line := range strings.Split(raw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			items = append(items, filepath.SplitList(line)...)
		}
	}
	return normalize(items)
}

func normalize(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		p := strings.TrimSpace(item)
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

// Manager 管理授权目录与库根目录。
type Manager struct {
	st        *store.Store
	roots     []string
	realRoots []string
}

// New 创建管理器；roots 为飞牛授权的目录列表。
func New(st *store.Store, roots []string) *Manager {
	m := &Manager{st: st, roots: roots}
	for _, r := range roots {
		if real, err := filepath.EvalSymlinks(r); err == nil {
			m.realRoots = append(m.realRoots, filepath.Clean(real))
		}
	}
	return m
}

// Authorized 返回授权目录列表的副本。
func (m *Manager) Authorized() []string {
	return append([]string(nil), m.roots...)
}

// Allowed 判断路径是否落在授权目录内（含目录本身）。
// 先做字面比较，再尽量用解析软链接后的真实路径复核，防止跳出授权范围。
func (m *Manager) Allowed(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	p := filepath.Clean(path)
	if withinAny(p, m.roots) {
		if real, err := filepath.EvalSymlinks(p); err == nil && real != p {
			return withinAny(filepath.Clean(real), m.realRoots)
		}
		return true
	}
	return false
}

func withinAny(p string, roots []string) bool {
	for _, root := range roots {
		r := filepath.Clean(root)
		if p == r {
			return true
		}
		if strings.HasPrefix(p, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// Add 把一个授权目录登记为库根目录。
func (m *Manager) Add(ctx context.Context, name, path string) (*store.Library, error) {
	p := strings.TrimSpace(path)
	if p == "" || !filepath.IsAbs(p) {
		return nil, ErrInvalidPath
	}
	p = filepath.Clean(p)
	if !m.Allowed(p) {
		return nil, ErrNotAllowed
	}

	info, err := os.Stat(p)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	if !info.IsDir() {
		return nil, ErrNotDirectory
	}
	// 确认可读：打不开目录时后续扫描必然失败，这里提前暴露。
	dir, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	defer func() { _ = dir.Close() }()
	// 空目录会返回 io.EOF，属于正常情况。
	if _, err := dir.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}

	if strings.TrimSpace(name) == "" {
		name = filepath.Base(p)
	}
	return m.st.CreateLibrary(ctx, strings.TrimSpace(name), p)
}

// List 返回已登记的库根目录。
func (m *Manager) List(ctx context.Context) ([]store.Library, error) {
	return m.st.ListLibraries(ctx)
}

// Rename 修改库的显示名称；只改记录，不触碰磁盘目录。
func (m *Manager) Rename(ctx context.Context, id int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrInvalidName
	}
	return m.st.UpdateLibraryName(ctx, id, name)
}

// Remove 删除库根目录（不触碰磁盘上的原始文件）。
func (m *Manager) Remove(ctx context.Context, id int64) error {
	return m.st.DeleteLibrary(ctx, id)
}

// OpenReadOnly 以只读方式打开授权目录内的文件，供扫描与阅读使用。
func (m *Manager) OpenReadOnly(path string) (*os.File, error) {
	if !m.Allowed(path) {
		return nil, ErrNotAllowed
	}
	return os.Open(filepath.Clean(path))
}
