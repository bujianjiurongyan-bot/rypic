package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/library"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// newReaderServer 准备一个含指定文件与卷记录的测试服务。
func newReaderServer(t *testing.T) (*Server, *store.Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "comics")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	st, err := store.OpenInDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := New("test", Options{
		DataDir:   t.TempDir(),
		DB:        st,
		Libraries: library.New(st, []string{root}),
	})
	return srv, st, root
}

func TestBookPDFStream(t *testing.T) {
	srv, st, root := newReaderServer(t)
	ctx := context.Background()

	lib, err := st.CreateLibrary(ctx, "漫画", root)
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	series, err := st.UpsertSeries(ctx, lib.ID, "矢量系列", "矢量系列", "")
	if err != nil {
		t.Fatalf("创建系列失败: %v", err)
	}

	content := "%PDF-1.7\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n"
	pdfPath := filepath.Join(root, "tiny.pdf")
	if err := os.WriteFile(pdfPath, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 PDF 失败: %v", err)
	}
	book, err := st.UpsertBook(ctx, store.Book{
		SeriesID: series.ID, Path: pdfPath, Title: "文字版",
		Format: "pdf", PageCount: 3, PDFMode: "vector",
	})
	if err != nil {
		t.Fatalf("写入卷失败: %v", err)
	}

	// 完整请求：整份文件、正确的类型与长度。
	rec := do(t, srv, http.MethodGet, "/api/books/"+itoa(book.ID)+"/pdf", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("Content-Type = %q，期望 application/pdf", ct)
	}
	if got := rec.Body.String(); got != content {
		t.Fatalf("响应体 = %q，期望原文", got)
	}
	if ar := rec.Header().Get("Accept-Ranges"); ar != "bytes" {
		t.Fatalf("Accept-Ranges = %q，期望 bytes", ar)
	}

	// 分段请求：pdf.js 靠 Range 按需读取，必须返回 206。
	req := httptest.NewRequest(http.MethodGet, "/api/books/"+itoa(book.ID)+"/pdf", nil)
	req.Header.Set("Range", "bytes=0-4")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("分段状态码 = %d，期望 206", rec.Code)
	}
	if got := rec.Body.String(); got != "%PDF-" {
		t.Fatalf("分段内容 = %q，期望 %%PDF-", got)
	}
	if cr := rec.Header().Get("Content-Range"); !strings.HasPrefix(cr, "bytes 0-4/") {
		t.Fatalf("Content-Range = %q，期望 bytes 0-4/N", cr)
	}

	// 非 PDF 卷：不给下载原始文件。
	imgPath := filepath.Join(root, "dir", "01.jpg")
	if err := os.MkdirAll(filepath.Dir(imgPath), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(imgPath, []byte("fake-image"), 0o644); err != nil {
		t.Fatalf("写入图片失败: %v", err)
	}
	dirBook, err := st.UpsertBook(ctx, store.Book{
		SeriesID: series.ID, Path: filepath.Dir(imgPath), Title: "散图",
		Format: "images", PageCount: 1,
	})
	if err != nil {
		t.Fatalf("写入散图卷失败: %v", err)
	}
	rec = do(t, srv, http.MethodGet, "/api/books/"+itoa(dirBook.ID)+"/pdf", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("散图卷状态码 = %d，期望 404", rec.Code)
	}

	// 不存在的卷。
	rec = do(t, srv, http.MethodGet, "/api/books/9999/pdf", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知卷状态码 = %d，期望 404", rec.Code)
	}
}
