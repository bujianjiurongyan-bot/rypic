package pages

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 200, G: 150, B: 60, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("生成 JPEG 失败: %v", err)
	}
	return buf.Bytes()
}

// makeImagePDF 构造 pages 页、每页一整张 DCTDecode 图的 PDF。
func makeImagePDF(t *testing.T, pages, imgW, imgH int) ([]byte, []byte) {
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

	// 对象编号：1 目录、2 页树、3..2+pages 页、随后是内容流、最后每页各一张图像。
	kids := ""
	for i := 1; i <= pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 2+i)
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>", nil)
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages), nil)
	content := []byte("q 595 0 0 842 0 0 cm /Im0 Do Q")
	for i := 1; i <= pages; i++ {
		writeObj(2+i, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] "+
			"/Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>",
			2+2*pages+i, 2+pages+i), nil)
	}
	for i := 1; i <= pages; i++ {
		writeObj(2+pages+i, fmt.Sprintf("<< /Length %d >>", len(content)), content)
	}
	// 每页用一张内容不同的图，避免共享 XObject 干扰页归属。
	for i := 1; i <= pages; i++ {
		writeObj(2+2*pages+i, fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d "+
			"/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>",
			imgW, imgH, len(jpg)), jpg)
	}

	total := 2 + 3*pages
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", total+1)
	for num := 1; num <= total; num++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[num])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", total+1, xrefPos)
	return buf.Bytes(), jpg
}

func TestPDFPageImage(t *testing.T) {
	data, wantJPEG := makeImagePDF(t, 1, 800, 1200)
	dir := t.TempDir()
	path := filepath.Join(dir, "scan.pdf")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写入 PDF 失败: %v", err)
	}
	cache, err := New(filepath.Join(dir, "pages"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	book := store.Book{ID: 3, Format: "pdf", Path: path}

	got, contentType, err := cache.Get(context.Background(), book, 1)
	if err != nil {
		t.Fatalf("取第 1 页失败: %v", err)
	}
	if contentType != "image/jpeg" {
		t.Fatalf("内容类型 = %q", contentType)
	}
	raw, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("读取缓存失败: %v", err)
	}
	if !bytes.Equal(raw, wantJPEG) {
		t.Fatalf("页图与原始 JPEG 不一致: %d vs %d", len(raw), len(wantJPEG))
	}

	// 越界页应报错。
	if _, _, err := cache.Get(context.Background(), book, 2); err == nil {
		t.Fatal("超出页数应报错")
	}
}

// TestBatchExtraction 验证一次解析会顺带把后续几页也写进缓存，
// 这是翻页不再逐页重解析的关键。
func TestBatchExtraction(t *testing.T) {
	data, _ := makeImagePDF(t, 4, 800, 1200)
	dir := t.TempDir()
	path := filepath.Join(dir, "book.pdf")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写入 PDF 失败: %v", err)
	}
	cache, err := New(filepath.Join(dir, "pages"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	book := store.Book{ID: 9, Format: "pdf", Path: path, PageCount: 4}

	if _, _, err := cache.Get(context.Background(), book, 1); err != nil {
		t.Fatalf("取第 1 页失败: %v", err)
	}
	for p := 1; p <= 4; p++ {
		if _, err := os.Stat(cache.cachedPath(9, p)); err != nil {
			t.Fatalf("第 %d 页未被批量预抽: %v", p, err)
		}
	}
}

// TestArchivePages 验证 CBZ 按条目取页。
func TestArchivePages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "book.cbz")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	want := makeJPEG(t, 40, 60)
	for _, name := range []string{"001.jpg", "002.jpg", "003.jpg"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("创建条目失败: %v", err)
		}
		if _, err := w.Write(want); err != nil {
			t.Fatalf("写入条目失败: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭压缩包失败: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写入压缩包失败: %v", err)
	}

	cache, err := New(filepath.Join(t.TempDir(), "pages"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	book := store.Book{ID: 11, Format: "cbz", Path: path, PageCount: 3}

	got, contentType, err := cache.Get(context.Background(), book, 2)
	if err != nil {
		t.Fatalf("取第 2 页失败: %v", err)
	}
	if contentType != "image/jpeg" {
		t.Fatalf("内容类型 = %q", contentType)
	}
	raw, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("读取缓存失败: %v", err)
	}
	if !bytes.Equal(raw, want) {
		t.Fatalf("页内容不一致: %d vs %d", len(raw), len(want))
	}
	if _, _, err := cache.Get(context.Background(), book, 9); err == nil {
		t.Fatal("越界页应报错")
	}
}

func TestImageDirPages(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"003.png", "001.png", "002.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), makeJPEG(t, 20, 30), 0o644); err != nil {
			t.Fatalf("写入图片失败: %v", err)
		}
	}
	cache, err := New(filepath.Join(t.TempDir(), "pages"))
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	book := store.Book{ID: 1, Format: "images", Path: dir}

	if n, err := Count(dir); err != nil || n != 3 {
		t.Fatalf("图片数 = %d, err=%v", n, err)
	}
	path, _, err := cache.Get(context.Background(), book, 2)
	if err != nil {
		t.Fatalf("取第 2 页失败: %v", err)
	}
	if filepath.Base(path) != "002.png" {
		t.Fatalf("第 2 页 = %q，期望 002.png", filepath.Base(path))
	}
	if _, _, err := cache.Get(context.Background(), book, 4); err == nil {
		t.Fatal("越界页应报错")
	}
}
