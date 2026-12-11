package cover

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/pdf"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// makeJPEG 生成一张纯色 JPEG，用作 PDF 内的整页图像。
func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y += 40 {
		for x := 0; x < w; x += 40 {
			img.Set(x, y, color.RGBA{R: 200, G: 150, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("生成 JPEG 失败: %v", err)
	}
	return buf.Bytes()
}

// makeImagePDF 构造一个「整页一张 DCTDecode 图」的 PDF。
func makeImagePDF(t *testing.T, imgW, imgH int) ([]byte, []byte) {
	t.Helper()
	jpg := makeJPEG(t, imgW, imgH)

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offsets := make(map[int]int)
	writeObj := func(num int, head string, stream []byte) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\n", num, head)
		if stream != nil {
			buf.WriteString("stream\n")
			buf.Write(stream)
			buf.WriteString("\nendstream\n")
		}
		buf.WriteString("endobj\n")
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>", nil)
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", nil)
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] "+
		"/Resources << /XObject << /Im0 5 0 R >> >> /Contents 4 0 R >>", nil)

	content := []byte("q 595 0 0 842 0 0 cm /Im0 Do Q")
	writeObj(4, fmt.Sprintf("<< /Length %d >>", len(content)), content)

	head := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d "+
		"/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>",
		imgW, imgH, len(jpg))
	writeObj(5, head, jpg)

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 6\n0000000000 65535 f \n")
	for num := 1; num <= 5; num++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[num])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefPos)
	return buf.Bytes(), jpg
}

func TestCoverFromImagePDF(t *testing.T) {
	data, wantJPEG := makeImagePDF(t, 800, 1200)
	dir := t.TempDir()
	path := filepath.Join(dir, "scan.pdf")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写入 PDF 失败: %v", err)
	}

	// 整页单图应被判为 image 模式。
	info, err := pdf.Inspect(context.Background(), path)
	if err != nil {
		t.Fatalf("探测失败: %v", err)
	}
	if info.Mode != pdf.ModeImage {
		t.Fatalf("模式 = %q，期望 %q", info.Mode, pdf.ModeImage)
	}

	cache, err := New(filepath.Join(dir, "covers"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	got, contentType, err := cache.Get(context.Background(), store.Book{
		ID: 7, Format: "pdf", Path: path,
	})
	if err != nil {
		t.Fatalf("提取封面失败: %v", err)
	}
	if contentType != "image/jpeg" {
		t.Fatalf("内容类型 = %q，期望 image/jpeg", contentType)
	}
	raw, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("读取封面缓存失败: %v", err)
	}
	if !bytes.Equal(raw, wantJPEG) {
		t.Fatalf("封面内容与原始 JPEG 不一致: %d vs %d 字节", len(raw), len(wantJPEG))
	}

	// 第二次应命中缓存（即使源文件被删也能返回）。
	if err := os.Remove(path); err != nil {
		t.Fatalf("删除源文件失败: %v", err)
	}
	again, _, err := cache.Get(context.Background(), store.Book{ID: 7, Format: "pdf", Path: path})
	if err != nil || again != got {
		t.Fatalf("缓存未命中: %v %q", err, again)
	}
}

func TestCoverFromArchive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "book.cbz")
	jpg := makeJPEG(t, 400, 600)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"002.jpg", "001.jpg"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("创建条目失败: %v", err)
		}
		if _, err := w.Write(jpg); err != nil {
			t.Fatalf("写入条目失败: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭压缩包失败: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写入压缩包失败: %v", err)
	}

	cache, err := New(filepath.Join(dir, "covers"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	got, contentType, err := cache.Get(context.Background(), store.Book{
		ID: 12, Format: "cbz", Path: path,
	})
	if err != nil {
		t.Fatalf("压缩包封面失败: %v", err)
	}
	if contentType != "image/jpeg" {
		t.Fatalf("内容类型 = %q", contentType)
	}
	raw, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("读取封面失败: %v", err)
	}
	if !bytes.Equal(raw, jpg) {
		t.Fatal("封面内容与条目不一致")
	}
}

func TestCoverFromImageDir(t *testing.T) {
	dir := t.TempDir()
	// 文件名故意乱序，验证取了排序后的第一张。
	for _, name := range []string{"b.jpg", "a.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), makeJPEG(t, 40, 40), 0o644); err != nil {
			t.Fatalf("写入图片失败: %v", err)
		}
	}
	cache, err := New(filepath.Join(t.TempDir(), "covers"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	path, contentType, err := cache.Get(context.Background(), store.Book{
		ID: 1, Format: "images", Path: dir,
	})
	if err != nil {
		t.Fatalf("目录封面失败: %v", err)
	}
	if filepath.Base(path) != "a.jpg" {
		t.Fatalf("封面 = %q，期望 a.jpg", filepath.Base(path))
	}
	if contentType != "image/jpeg" {
		t.Fatalf("内容类型 = %q", contentType)
	}
}

func TestCoverUnsupported(t *testing.T) {
	cache, err := New(filepath.Join(t.TempDir(), "covers"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	if _, _, err := cache.Get(context.Background(), store.Book{Format: "cbz"}); !errors.Is(err, ErrNoCover) {
		t.Fatalf("cbz 应返回 ErrNoCover，实际 %v", err)
	}
}
