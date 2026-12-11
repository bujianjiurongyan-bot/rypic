// Package pdf 负责 PDF 的基础探测：页数与「是否为整页图像」判断。
//
// 判断依据：抽取前几页的图像，若每页都只有一张大图，则视为图像型，
// 可直接按页输出原图；否则回退前端 pdf.js 渲染（需求 FR-50 / FR-51）。
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"io"
	"os"
	"strconv"

	_ "image/gif"  // 注册解码器，供 image.DecodeConfig 使用
	_ "image/jpeg" // 灰度/彩色扫描件常见格式
	_ "image/png"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// ImageSize 返回图像的像素边长。
// pdfcpu 对 DCTDecode 图像常常给不出 Width/Height，这里回退到解码图像头。
// 注意：会消费 img 的 Reader，调用方不应再复用同一个 model.Image。
func ImageSize(img model.Image) (int, int) {
	if img.Width > 0 && img.Height > 0 {
		return img.Width, img.Height
	}
	data, err := io.ReadAll(io.LimitReader(img.Reader, 8<<20))
	if err != nil {
		return 0, 0
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// Mode 表示 PDF 的呈现方式。
type Mode string

const (
	// ModeImage 表示整页单图，可直接抽出图片阅读。
	ModeImage Mode = "image"
	// ModeVector 表示含文字/矢量内容，需前端渲染。
	ModeVector Mode = "vector"
)

// Info 是探测结果。
type Info struct {
	Pages int
	Mode  Mode
}

// ErrInvalid 表示文件不是可解析的 PDF。
var ErrInvalid = errors.New("pdf: 无法解析的 PDF")

// ErrNoImage 表示该页没有可直出的图像（典型是文字版 PDF）。
var ErrNoImage = errors.New("pdf: 该页没有可用图像")

// ErrComposite 表示该页由多张图拼版，直出单图会缺内容。
var ErrComposite = errors.New("pdf: 该页由多张图拼成，暂不支持直出")

// maxImageBytes 限制单页图像的读取上限，防止畸形 PDF 撑爆内存。
const maxImageBytes = 32 << 20

// ExtractImages 批量抽取指定页的所有位图，逐张回调。
// 一次调用只解析一遍 PDF，调用方按页聚合可以显著降低翻页延迟。
func ExtractImages(ctx context.Context, rs io.ReadSeeker, selected []string, visit func(page int, data []byte, area, w, h int)) error {
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed

	// 注意：回调第三个参数不是页码，而是「页码最大位数」（用于文件名格式化），
	// 真正的页码在 img.PageNr 上。
	return api.ExtractImages(ctx, rs, selected, func(img model.Image, _ bool, _ int) error {
		if img.IsImgMask || img.Thumb {
			return nil
		}
		data, rerr := io.ReadAll(io.LimitReader(img.Reader, maxImageBytes))
		if rerr != nil || len(data) == 0 {
			return nil
		}
		w, h := ImageSize(img) // 注意：会消费 Reader，必须放在读取之后
		if w <= 0 || h <= 0 {
			if cfg, _, derr := image.DecodeConfig(bytes.NewReader(data)); derr == nil {
				w, h = cfg.Width, cfg.Height
			}
		}
		visit(img.PageNr, data, w*h, w, h)
		return nil
	}, conf)
}

// ExtractPageImage 抽取指定页中面积最大的图像字节。
// 对「抽图模式」的漫画做到零转码直出；文字版 PDF 会返回 ErrNoImage。
func ExtractPageImage(ctx context.Context, path string, page int) ([]byte, error) {
	if page <= 0 {
		return nil, fmt.Errorf("pdf: 页码无效: %d", page)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("pdf: 打开文件失败: %w", err)
	}
	defer func() { _ = f.Close() }()

	var (
		best             []byte
		bestHash         uint64
		bestArea         int
		secondArea       int
		count            int
		bestW, bestH     int
		secondW, secondH int
	)
	err = ExtractImages(ctx, f, []string{strconv.Itoa(page)}, func(_ int, data []byte, area, w, h int) {
		count++
		// 同一张图被多次引用（平铺背景等）不算拼版。
		hash := fnv.New64a()
		_, _ = hash.Write(data)
		if best != nil && hash.Sum64() == bestHash {
			return
		}
		switch {
		case area > bestArea:
			secondArea, secondW, secondH = bestArea, bestW, bestH
			best, bestArea, bestW, bestH = data, area, w, h
			bestHash = hash.Sum64()
		case area > secondArea:
			secondArea, secondW, secondH = area, w, h
		}
	})
	if err != nil {
		return nil, fmt.Errorf("pdf: 抽取第 %d 页失败: %w", page, err)
	}
	if len(best) == 0 {
		return nil, fmt.Errorf("%w：第 %d 页检测到 %d 张图", ErrNoImage, page, count)
	}
	// 第二大的图接近第一张时，说明整页是多图拼版，只出单图会缺内容。
	if secondArea > 0 && secondArea*2 >= bestArea {
		return nil, fmt.Errorf("%w：第 %d 页有 %d 张图（%d×%d 与 %d×%d）",
			ErrComposite, page, count, bestW, bestH, secondW, secondH)
	}
	return best, nil
}

// samplePages 是用于判断类型的采样页数上限。
const samplePages = 3

// minImageSide 是「整页大图」的最小边长；小于该值更可能是图标或装饰。
const minImageSide = 600

// Inspect 读取 PDF 页数并判断类型。ctx 用于控制单个文件的最长耗时。
func Inspect(ctx context.Context, path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, fmt.Errorf("pdf: 打开文件失败: %w", err)
	}
	defer func() { _ = f.Close() }()

	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	conf.Optimize = false

	pctx, err := api.ReadContext(ctx, f, conf)
	if err != nil {
		return Info{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	// 读取阶段不会自动求页数，需要显式触发。
	if err := pctx.EnsurePageCount(); err != nil {
		return Info{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	info := Info{Pages: pctx.PageCount, Mode: ModeVector}
	if info.Pages <= 0 {
		return Info{}, fmt.Errorf("%w: 页数为 0", ErrInvalid)
	}

	// 采样前若干页：每页都恰好一张大图才算图像型。
	n := info.Pages
	if n > samplePages {
		n = samplePages
	}
	pages := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		pages = append(pages, fmt.Sprintf("%d", i))
	}

	type pageStat struct {
		total int
		big   int
	}
	stats := make(map[int]*pageStat, n)
	if _, err := f.Seek(0, 0); err != nil {
		return info, nil
	}

	err = api.ExtractImages(ctx, f, pages, func(img model.Image, single bool, _ int) error {
		// 同样注意：第三个参数是页码位数，页码取 img.PageNr。
		st := stats[img.PageNr]
		if st == nil {
			st = &pageStat{}
			stats[img.PageNr] = st
		}
		st.total++
		// DCTDecode 图像的 Width/Height 常常是 0，需要自己解码图像头。
		w, h := ImageSize(img)
		switch {
		case w == 0 || h == 0:
			// 尺寸未知时，只认「整页唯一一张图」这一条线索。
			if single {
				st.big++
			}
		case w >= minImageSide && h >= minImageSide:
			st.big++
		}
		return nil
	}, conf)
	if err != nil {
		// 抽取失败不影响页数，交给前端回退渲染。
		return info, nil
	}

	allImage := len(stats) == n
	for _, st := range stats {
		if st.total == 0 || st.big == 0 || st.total > 1 {
			allImage = false
			break
		}
	}
	if allImage {
		info.Mode = ModeImage
	}
	return info, nil
}
