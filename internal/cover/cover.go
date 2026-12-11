// Package cover 生成并缓存书籍封面。
//
// 规则（需求 FR-64）：默认取第一页。图像型 PDF 直接抽出第一页图像；
// 散图目录取排序后的第一张图；其他格式暂不提供封面。
// 缓存落在数据目录，原始漫画目录保持只读。
package cover

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

const (
	// minImageSide 小于该边长的图视为图标，不作为封面。
	minImageSide = 200
	// maxImageBytes 限制单张封面的读取上限，防止畸形 PDF 撑爆内存。
	maxImageBytes = 32 << 20
)

// ErrNoCover 表示该卷暂时无法生成封面。
var ErrNoCover = errors.New("cover: 无法生成封面")

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true,
}

// Cache 负责封面提取与本地缓存。
type Cache struct {
	dir string
	mu  sync.Mutex
}

// New 创建封面缓存，dir 通常是 <数据目录>/cache/covers。
func New(dir string) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cover: 创建缓存目录失败: %w", err)
	}
	return &Cache{dir: dir}, nil
}

// Get 返回封面文件路径与内容类型。encrypted 等无法处理的情况返回 ErrNoCover。
func (c *Cache) Get(ctx context.Context, book store.Book) (string, string, error) {
	switch book.Format {
	case "pdf":
		return c.fromPDF(ctx, book)
	case "images":
		return c.fromImageDir(book)
	default:
		return "", "", fmt.Errorf("%w: 暂不支持 %s", ErrNoCover, book.Format)
	}
}

// cachedPath 是缓存文件路径；不带扩展名，内容类型在返回时嗅探。
func (c *Cache) cachedPath(bookID int64) string {
	return filepath.Join(c.dir, fmt.Sprintf("%d.cover", bookID))
}

// fromPDF 抽取第一页图像并落缓存。
func (c *Cache) fromPDF(ctx context.Context, book store.Book) (string, string, error) {
	path := c.cachedPath(book.ID)
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	// 同一本书并发请求时串行化，避免重复解析大文件。
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return path, sniff(path), nil
	}

	f, err := os.Open(book.Path)
	if err != nil {
		return "", "", fmt.Errorf("%w: 打开 PDF 失败: %v", ErrNoCover, err)
	}
	defer func() { _ = f.Close() }()

	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed

	// 取第一页中面积最大的一张图，忽略遮罩、缩略图与小图标。
	// 注意 DCTDecode 的 Width/Height 可能为 0，需要解码图像头补尺寸。
	var (
		best     []byte
		bestArea int
	)
	extractErr := api.ExtractImages(ctx, f, []string{"1"}, func(img model.Image, _ bool, _ int) error {
		if img.IsImgMask || img.Thumb {
			return nil
		}
		data, rerr := io.ReadAll(io.LimitReader(img.Reader, maxImageBytes))
		if rerr != nil || len(data) == 0 {
			return nil
		}
		w, h := img.Width, img.Height
		if w <= 0 || h <= 0 {
			if cfg, _, derr := image.DecodeConfig(bytes.NewReader(data)); derr == nil {
				w, h = cfg.Width, cfg.Height
			}
		}
		if w > 0 && h > 0 && (w < minImageSide || h < minImageSide) {
			return nil
		}
		area := w * h
		if best == nil || area > bestArea {
			best, bestArea = data, area
		}
		return nil
	}, conf)
	if extractErr != nil || len(best) == 0 {
		return "", "", fmt.Errorf("%w: PDF 首页没有可用图像", ErrNoCover)
	}

	if err := writeAtomic(path, best); err != nil {
		return "", "", err
	}
	return path, sniff(path), nil
}

// fromImageDir 直接使用目录内排序第一张图片，不复制文件。
func (c *Cache) fromImageDir(book store.Book) (string, string, error) {
	entries, err := os.ReadDir(book.Path)
	if err != nil {
		return "", "", fmt.Errorf("%w: 读取目录失败: %v", ErrNoCover, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if imageExts[strings.ToLower(filepath.Ext(e.Name()))] {
			files = append(files, e.Name())
		}
	}
	if len(files) == 0 {
		return "", "", fmt.Errorf("%w: 目录内没有图片", ErrNoCover)
	}
	sort.Strings(files)
	full := filepath.Join(book.Path, files[0])
	return full, sniff(full), nil
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("cover: 写入缓存失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("cover: 提交缓存失败: %w", err)
	}
	return nil
}

// sniff 用前 512 字节嗅探内容类型，失败时退回 JPEG。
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

// Clear 删除封面缓存（设置页「清理缓存」用）。
func (c *Cache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return fmt.Errorf("cover: 读取缓存目录失败: %w", err)
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(c.dir, e.Name())); err != nil {
			return fmt.Errorf("cover: 清理缓存失败: %w", err)
		}
	}
	return nil
}
