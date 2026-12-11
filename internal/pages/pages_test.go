package pages

import (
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

// makeImagePDF 构造单页、整页一张 DCTDecode 图的 PDF。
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
	writeObj(5, fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d "+
		"/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>",
		imgW, imgH, len(jpg)), jpg)

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 6\n0000000000 65535 f \n")
	for num := 1; num <= 5; num++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[num])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefPos)
	return buf.Bytes(), jpg
}

func TestPDFPageImage(t *testing.T) {
	data, wantJPEG := makeImagePDF(t, 800, 1200)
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
