// Package pdf 负责 PDF 的基础探测：页数与「是否为整页图像」判断。
//
// 判断依据：抽取前几页的图像，若每页都只有一张大图，则视为图像型，
// 可直接按页输出原图；否则回退前端 pdf.js 渲染（需求 FR-50 / FR-51）。
package pdf

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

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

	err = api.ExtractImages(ctx, f, pages, func(img model.Image, _ bool, pageNr int) error {
		st := stats[pageNr]
		if st == nil {
			st = &pageStat{}
			stats[pageNr] = st
		}
		st.total++
		if img.Width >= minImageSide && img.Height >= minImageSide {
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
