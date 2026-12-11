// Package pages 按页提供漫画图像。
//
// 图像型 PDF 直接抽出该页原图并缓存，避免每次翻页重复解析；
// 散图目录直接返回排序后的第 N 张原文件，不复制。
package pages

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gitee.com/bujianjiurongyan/rypic/internal/pdf"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// ErrNoPage 表示该页不存在或没有可直出的图像。
var ErrNoPage = errors.New("pages: 该页不可用")

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true,
}

// Cache 负责页图提取与本地缓存。
type Cache struct {
	dir string
	mu  sync.Mutex
}

// New 创建页缓存，dir 通常是 <数据目录>/cache/pages。
func New(dir string) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("pages: 创建缓存目录失败: %w", err)
	}
	return &Cache{dir: dir}, nil
}

// Get 返回第 page 页（从 1 开始）的图像文件路径与内容类型。
func (c *Cache) Get(ctx context.Context, book store.Book, page int) (string, string, error) {
	if page <= 0 {
		return "", "", fmt.Errorf("%w: 页码无效", ErrNoPage)
	}
	switch book.Format {
	case "pdf":
		return c.fromPDF(ctx, book, page)
	case "images":
		return c.fromImageDir(book, page)
	default:
		return "", "", fmt.Errorf("%w: 暂不支持 %s", ErrNoPage, book.Format)
	}
}

func (c *Cache) cachedPath(bookID int64, page int) string {
	return filepath.Join(c.dir, strconv.FormatInt(bookID, 10), strconv.Itoa(page)+".page")
}

// fromPDF 抽取指定页图像并落缓存。
func (c *Cache) fromPDF(ctx context.Context, book store.Book, page int) (string, string, error) {
	path := c.cachedPath(book.ID, page)
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	// 同一页并发请求时串行化，避免同一页被重复解析。
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	data, err := pdf.ExtractPageImage(ctx, book.Path, page)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrNoPage, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", "", fmt.Errorf("pages: 创建缓存目录失败: %w", err)
	}
	if err := writeAtomic(path, data); err != nil {
		return "", "", err
	}
	return path, sniff(path), nil
}

// fromImageDir 返回目录内排序后的第 page 张图片。
func (c *Cache) fromImageDir(book store.Book, page int) (string, string, error) {
	files, err := listImages(book.Path)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrNoPage, err)
	}
	if page > len(files) {
		return "", "", fmt.Errorf("%w: 只有 %d 张图", ErrNoPage, len(files))
	}
	full := files[page-1]
	return full, sniff(full), nil
}

// Count 返回散图目录的图片数量。
func Count(dir string) (int, error) {
	files, err := listImages(dir)
	if err != nil {
		return 0, err
	}
	return len(files), nil
}

func listImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if imageExts[strings.ToLower(filepath.Ext(e.Name()))] {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, filepath.Join(dir, n))
	}
	return out, nil
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("pages: 写入缓存失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("pages: 提交缓存失败: %w", err)
	}
	return nil
}

func sniff(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "image/jpeg"
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	if n == 0 {
		return "image/jpeg"
	}
	ct := http.DetectContentType(buf[:n])
	if !strings.HasPrefix(ct, "image/") {
		return "image/jpeg"
	}
	return ct
}
