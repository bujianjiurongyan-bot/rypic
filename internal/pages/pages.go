// Package pages 按页提供漫画图像。
//
// 关键性能点：pdfcpu 每次调用都会重新解析整个 PDF（ReadAndValidate），
// 逐页调用时每次翻页都要付一次全量解析的代价。因此这里按「批」抽取：
// 请求第 N 页时一次性解析 N..N+batchPages-1，写进缓存，后续翻页直接命中。
// 散图目录无需解析，直接返回排序后的第 N 张原文件。
package pages

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gitee.com/bujianjiurongyan/rypic/internal/archive"
	"gitee.com/bujianjiurongyan/rypic/internal/pdf"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// ErrNoPage 表示该页不存在或没有可直出的图像。
var ErrNoPage = errors.New("pages: 该页不可用")

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true,
}

const (
	// batchPages 是单次解析覆盖的页数。解析成本固定，批越大越省，
	// 但预抽的图会占用一点磁盘，6 页是个折中。
	batchPages = 6
	// maxBufferBytes 限制一次批量抽取在内存中暂存的总字节数。
	maxBufferBytes = 64 << 20
)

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
	case "cbz", "zip":
		return c.fromArchive(ctx, book, page)
	case "images":
		return c.fromImageDir(book, page)
	default:
		return "", "", fmt.Errorf("%w: 暂不支持 %s", ErrNoPage, book.Format)
	}
}

func (c *Cache) cachedPath(bookID int64, page int) string {
	return filepath.Join(c.dir, strconv.FormatInt(bookID, 10), strconv.Itoa(page)+".page")
}

// fromPDF 抽取指定页；未命中时批量抽取相邻若干页。
func (c *Cache) fromPDF(ctx context.Context, book store.Book, page int) (string, string, error) {
	path := c.cachedPath(book.ID, page)
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	last := page + batchPages - 1
	if book.PageCount > 0 && last > book.PageCount {
		last = book.PageCount
	}
	reasons, err := c.extractRange(ctx, book, page, last)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}
	if reason, ok := reasons[page]; ok {
		return "", "", reason
	}
	return "", "", fmt.Errorf("%w: 第 %d 页", ErrNoPage, page)
}

// pageCandidate 记录一页里面积最大的两张图与图片总数。
type pageCandidate struct {
	best, second                   []byte
	bestArea, secondArea           int
	bestW, bestH, secondW, secondH int
	bestHash                       uint64
	count                          int
}

func hashBytes(b []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64()
}

// extractRange 一次解析抽取 [from, to] 的页图并落缓存，
// 返回无法直出的页及其原因。
func (c *Cache) extractRange(ctx context.Context, book store.Book, from, to int) (map[int]error, error) {
	f, err := os.Open(book.Path)
	if err != nil {
		return nil, fmt.Errorf("pages: 打开文件失败: %w", err)
	}
	defer func() { _ = f.Close() }()

	selected := make([]string, 0, to-from+1)
	for p := from; p <= to; p++ {
		selected = append(selected, strconv.Itoa(p))
	}

	cands := make(map[int]*pageCandidate, len(selected))
	buffered := 0

	err = pdf.ExtractImages(ctx, f, selected, func(page int, data []byte, area, w, h int) {
		st := cands[page]
		if st == nil {
			st = &pageCandidate{}
			cands[page] = st
		}
		st.count++
		// 超出内存预算后只统计张数，不再缓存图像。
		if area <= 0 || buffered > maxBufferBytes {
			return
		}
		// 同一张图被页面多次引用（平铺背景等）不算拼版。
		hash := hashBytes(data)
		if st.best != nil && hash == st.bestHash {
			return
		}
		switch {
		case area > st.bestArea:
			st.second, st.secondArea, st.secondW, st.secondH = st.best, st.bestArea, st.bestW, st.bestH
			st.best, st.bestArea, st.bestW, st.bestH = data, area, w, h
			st.bestHash = hash
		case area > st.secondArea:
			st.second, st.secondArea, st.secondW, st.secondH = data, area, w, h
		}
		buffered += len(data)
	})
	if err != nil {
		return nil, fmt.Errorf("pages: 解析 PDF 失败: %w", err)
	}

	reasons := make(map[int]error)
	for p := from; p <= to; p++ {
		st := cands[p]
		if st == nil || len(st.best) == 0 {
			count := 0
			if st != nil {
				count = st.count
			}
			reasons[p] = fmt.Errorf("%w：第 %d 页检测到 %d 张图", ErrNoPage, p, count)
			continue
		}
		if st.secondArea > 0 && st.secondArea*2 >= st.bestArea {
			reasons[p] = fmt.Errorf("%w：第 %d 页有 %d 张图（%d×%d 与 %d×%d）",
				ErrNoPage, p, st.count, st.bestW, st.bestH, st.secondW, st.secondH)
			continue
		}
		path := c.cachedPath(book.ID, p)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return reasons, fmt.Errorf("pages: 创建缓存目录失败: %w", err)
		}
		if err := writeAtomic(path, st.best); err != nil {
			return reasons, err
		}
	}
	return reasons, nil
}

// fromArchive 从 CBZ/ZIP 中取出第 page 张图并缓存。
func (c *Cache) fromArchive(ctx context.Context, book store.Book, page int) (string, string, error) {
	path := c.cachedPath(book.ID, page)
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}

	entries, err := archive.List(book.Path)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrNoPage, err)
	}
	if page > len(entries) {
		return "", "", fmt.Errorf("%w: 只有 %d 页", ErrNoPage, len(entries))
	}
	data, err := archive.Read(book.Path, entries[page-1].Name)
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
