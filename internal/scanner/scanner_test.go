package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}
}

// writeCBZ 写一个包含 pages 张图片的 CBZ，用于验证压缩包页数探测。
func writeCBZ(t *testing.T, path string, pages int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 1; i <= pages; i++ {
		w, err := zw.Create(fmt.Sprintf("%03d.jpg", i))
		if err != nil {
			t.Fatalf("创建条目失败: %v", err)
		}
		if _, err := w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9}); err != nil {
			t.Fatalf("写入条目失败: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭压缩包失败: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写入压缩包失败: %v", err)
	}
}

// writePDF 写一个指定页数的空白 PDF，用于验证扫描时的页数探测。
func writePDF(t *testing.T, path string, pages int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, minimalPDF(pages), 0o644); err != nil {
		t.Fatalf("写入 PDF 失败: %v", err)
	}
}

func minimalPDF(pages int) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offsets := make(map[int]int)
	writeObj := func(num int, body string) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	kids := ""
	for i := 1; i <= pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 2+i)
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages))
	for i := 1; i <= pages; i++ {
		writeObj(2+i, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents %d 0 R >>", 2+pages+i))
	}
	for i := 1; i <= pages; i++ {
		writeObj(2+pages+i, "<< /Length 3 >>\nstream\nq Q\nendstream")
	}
	total := 2 + 2*pages
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", total+1)
	buf.WriteString("0000000000 65535 f \n")
	for num := 1; num <= total; num++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[num])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", total+1, xrefPos)
	return buf.Bytes()
}

func newScanner(t *testing.T, root string) (*Scanner, *store.Store, int64) {
	t.Helper()
	st, err := store.OpenInDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := st.CreateLibrary(context.Background(), "漫画", root)
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	return New(st), st, lib.ID
}

func TestScanTree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comics")
	writePDF(t, filepath.Join(root, "系列A", "01.pdf"), 2)
	writePDF(t, filepath.Join(root, "系列A", "02.pdf"), 3)
	writeFile(t, filepath.Join(root, "系列A", "__MACOSX", "._01.pdf"), 1)
	writeFile(t, filepath.Join(root, "系列A", "Thumbs.db"), 1)
	writeFile(t, filepath.Join(root, "系列A", ".DS_Store"), 1)
	writeFile(t, filepath.Join(root, "系列B", "第01卷", "001.jpg"), 5)
	writeFile(t, filepath.Join(root, "系列B", "第01卷", "002.jpg"), 5)
	writeFile(t, filepath.Join(root, ".hidden", "hidden.pdf"), 5)
	writePDF(t, filepath.Join(root, "单本.pdf"), 1)
	writeCBZ(t, filepath.Join(root, "系列C", "01.cbz"), 3)
	// 未实现的容器不该被登记成卷，否则书架上会出现点开就报错的条目。
	writeFile(t, filepath.Join(root, "系列D", "01.cbr"), 64)

	s, st, libID := newScanner(t, root)
	ctx := context.Background()

	var progressCalls int
	res, err := s.Scan(ctx, libID, Options{Progress: func(done, total int, current string) {
		progressCalls++
		if done > total {
			t.Errorf("进度超出总数: %d/%d", done, total)
		}
	}})
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}

	if res.Added != 5 {
		t.Fatalf("新增 = %d，期望 5（2 个 PDF + 1 个散图目录 + 1 个根目录单本 + 1 个 CBZ）", res.Added)
	}
	if res.Failed != 0 {
		t.Fatalf("失败 = %d，期望 0：%v", res.Failed, res.Errors)
	}
	if progressCalls == 0 {
		t.Fatal("进度回调未被调用")
	}

	// 归组检查：库根单本自成系列。
	series, err := st.ListSeries(ctx, libID, 60, 0)
	if err != nil {
		t.Fatalf("查询书架失败: %v", err)
	}
	if len(series) != 4 {
		t.Fatalf("系列数 = %d，期望 4：%+v", len(series), series)
	}

	// PDF 页数与类型应被探测到。
	pdfChecked := false
	for _, sr := range series {
		books, _ := st.ListBooksBySeries(ctx, sr.ID)
		for _, b := range books {
			if filepath.Base(b.Path) != "02.pdf" {
				continue
			}
			pdfChecked = true
			if b.PageCount != 3 {
				t.Fatalf("02.pdf 页数 = %d，期望 3", b.PageCount)
			}
			if b.PDFMode != "vector" {
				t.Fatalf("02.pdf 类型 = %q，期望 vector", b.PDFMode)
			}
		}
	}
	if !pdfChecked {
		t.Fatal("没有找到 02.pdf，页数探测未生效")
	}

	// CBZ 页数应来自压缩包条目数。
	cbzChecked := false
	for _, sr := range series {
		books, _ := st.ListBooksBySeries(ctx, sr.ID)
		for _, b := range books {
			if b.Format != "cbz" {
				continue
			}
			cbzChecked = true
			if b.PageCount != 3 {
				t.Fatalf("CBZ 页数 = %d，期望 3", b.PageCount)
			}
		}
	}
	if !cbzChecked {
		t.Fatal("没有识别出 CBZ")
	}

	// 散图目录页数 = 图片数。
	var found bool
	for _, sr := range series {
		books, err := st.ListBooksBySeries(ctx, sr.ID)
		if err != nil {
			t.Fatalf("查询卷失败: %v", err)
		}
		for _, b := range books {
			if b.Format == "images" {
				found = true
				if b.PageCount != 2 {
					t.Fatalf("散图页数 = %d，期望 2", b.PageCount)
				}
			}
		}
	}
	if !found {
		t.Fatal("没有识别出散图目录")
	}

	// 垃圾文件不应进入库。
	for _, sr := range series {
		books, _ := st.ListBooksBySeries(ctx, sr.ID)
		for _, b := range books {
			if filepath.Base(b.Path) == "Thumbs.db" || filepath.Base(b.Path) == ".DS_Store" {
				t.Fatalf("垃圾文件被收录: %s", b.Path)
			}
			switch b.Format {
			case "pdf", "cbz", "zip", "images":
			default:
				t.Fatalf("未实现的格式被登记: %s (%s)", b.Path, b.Format)
			}
		}
	}

	// 第二次扫描：全部跳过。
	res2, err := s.Scan(ctx, libID, Options{})
	if err != nil {
		t.Fatalf("重复扫描失败: %v", err)
	}
	if res2.Added != 0 || res2.Updated != 0 || res2.Skipped != res.Added {
		t.Fatalf("增量结果异常: %+v", res2)
	}

	// 修改一个文件：应记为更新。
	writePDF(t, filepath.Join(root, "系列A", "01.pdf"), 5)
	res3, err := s.Scan(ctx, libID, Options{})
	if err != nil {
		t.Fatalf("第三次扫描失败: %v", err)
	}
	if res3.Updated != 1 {
		t.Fatalf("更新数 = %d，期望 1：%+v", res3.Updated, res3)
	}

	// 删除磁盘文件后再扫：该卷应被下架。
	if err := os.Remove(filepath.Join(root, "系列A", "02.pdf")); err != nil {
		t.Fatalf("删除文件失败: %v", err)
	}
	res4, err := s.Scan(ctx, libID, Options{})
	if err != nil {
		t.Fatalf("下架扫描失败: %v", err)
	}
	if res4.Removed != 1 {
		t.Fatalf("下架数 = %d，期望 1：%+v", res4.Removed, res4)
	}
	if n, _ := st.CountBooks(ctx); n != 4 {
		t.Fatalf("下架后卷数 = %d，期望 4", n)
	}

	// 扫描任务应已落库为 done。
	job, err := st.LatestScanJob(ctx, libID)
	if err != nil {
		t.Fatalf("查询扫描任务失败: %v", err)
	}
	if job.Status != store.ScanStatusDone {
		t.Fatalf("任务状态 = %q，期望 done", job.Status)
	}
	if lib, _ := st.GetLibrary(ctx, libID); lib.LastScanAt == nil {
		t.Fatal("库的扫描时间未更新")
	}
}

// TestCancelScan 验证扫描可以在中途被取消，并把任务标记为 canceled。
func TestCancelScan(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comics")
	for i := 1; i <= 25; i++ {
		writePDF(t, filepath.Join(root, "系列", fmt.Sprintf("%02d.pdf", i)), 1)
	}

	s, st, libID := newScanner(t, root)
	ctx := context.Background()

	var canceled bool
	res, err := s.Scan(ctx, libID, Options{Progress: func(done, total int, current string) {
		if !canceled {
			canceled = true
			if !s.Cancel(libID) {
				t.Error("Cancel 应返回 true")
			}
		}
	}})
	if err == nil {
		t.Fatal("取消后应返回错误")
	}
	if res == nil || res.Total != 25 {
		t.Fatalf("结果异常: %+v", res)
	}

	job, err := st.LatestScanJob(ctx, libID)
	if err != nil {
		t.Fatalf("读取任务失败: %v", err)
	}
	if job.Status != store.ScanStatusCanceled {
		t.Fatalf("任务状态 = %q，期望 canceled", job.Status)
	}
	// 取消后不应再有库扫描占用标记。
	if s.Running(libID) {
		t.Fatal("取消后仍标记为运行中")
	}
	if s.Cancel(libID) {
		t.Fatal("没有任务时 Cancel 应返回 false")
	}
}

// TestPruneGuardWhenRootMissing 模拟存储未挂载：根目录整体不可访问时不能下架。
func TestPruneGuardWhenRootMissing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comics")
	writePDF(t, filepath.Join(root, "a.pdf"), 1)

	s, st, libID := newScanner(t, root)
	ctx := context.Background()
	if _, err := s.Scan(ctx, libID, Options{}); err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}

	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("删除根目录失败: %v", err)
	}
	res, err := s.Scan(ctx, libID, Options{})
	if err != nil {
		t.Fatalf("根目录缺失时扫描应容错: %v", err)
	}
	if res.Removed != 0 {
		t.Fatalf("根目录缺失时不应下架，实际下架 %d", res.Removed)
	}
	if n, _ := st.CountBooks(ctx); n != 1 {
		t.Fatalf("卷被误删，剩余 %d", n)
	}
	if len(res.Errors) == 0 {
		t.Fatal("应记录跳过下架的原因")
	}
}

// writeCBZWithInfo 写一个带 ComicInfo.xml 的 CBZ。
func writeCBZWithInfo(t *testing.T, path string, pages int, xml string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 1; i <= pages; i++ {
		w, err := zw.Create(fmt.Sprintf("%03d.jpg", i))
		if err != nil {
			t.Fatalf("创建条目失败: %v", err)
		}
		if _, err := w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9}); err != nil {
			t.Fatalf("写入条目失败: %v", err)
		}
	}
	w, err := zw.Create("ComicInfo.xml")
	if err != nil {
		t.Fatalf("创建元数据条目失败: %v", err)
	}
	if _, err := w.Write([]byte(xml)); err != nil {
		t.Fatalf("写入元数据失败: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭压缩包失败: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写入压缩包失败: %v", err)
	}
}

func TestComicInfoMetadataAndFailures(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comics")
	writeCBZWithInfo(t, filepath.Join(root, "文件夹系列", "01.cbz"), 2, `<?xml version="1.0"?>
<ComicInfo>
  <Series>元数据系列</Series>
  <Number>7</Number>
  <Writer>某作者</Writer>
</ComicInfo>`)

	// 坏包：应登记为失败但保留在书架上，并写进失败清单。
	broken := filepath.Join(root, "文件夹系列", "broken.cbz")
	if err := os.WriteFile(broken, []byte("not a zip at all"), 0o644); err != nil {
		t.Fatalf("写入坏包失败: %v", err)
	}

	s, st, libID := newScanner(t, root)
	ctx := context.Background()
	res, err := s.Scan(ctx, libID, Options{})
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if res.Added != 2 {
		t.Fatalf("新增 = %d，期望 2", res.Added)
	}
	if res.Failed != 1 {
		t.Fatalf("失败 = %d，期望 1：%v", res.Failed, res.Errors)
	}

	// 系列名与作者应取自 ComicInfo.xml，卷号取 Number。
	series, err := st.ListSeries(ctx, libID, 60, 0)
	if err != nil {
		t.Fatalf("查询系列失败: %v", err)
	}
	var found bool
	for _, sr := range series {
		if sr.Title != "元数据系列" {
			continue
		}
		found = true
		if sr.Writer != "某作者" {
			t.Fatalf("作者 = %q，期望 某作者", sr.Writer)
		}
		books, _ := st.ListBooksBySeries(ctx, sr.ID)
		if len(books) != 1 {
			t.Fatalf("系列内卷数 = %d，期望 1", len(books))
		}
		if books[0].Volume != "7" {
			t.Fatalf("卷号 = %q，期望 7", books[0].Volume)
		}
		if books[0].PageCount != 2 {
			t.Fatalf("页数 = %d，期望 2", books[0].PageCount)
		}
	}
	if !found {
		t.Fatalf("没有按 ComicInfo.xml 归组，实际系列: %+v", series)
	}

	// 失败清单：坏包一条，原因可读。
	fails, err := st.ListScanFailures(ctx, libID, 10)
	if err != nil {
		t.Fatalf("读取失败清单失败: %v", err)
	}
	if len(fails) != 1 {
		t.Fatalf("失败清单 = %d 条，期望 1：%+v", len(fails), fails)
	}
	if !strings.HasSuffix(fails[0].Path, "broken.cbz") {
		t.Fatalf("失败路径 = %q", fails[0].Path)
	}
	if !strings.Contains(fails[0].Reason, "读取压缩包失败") {
		t.Fatalf("失败原因 = %q，期望包含读取压缩包失败", fails[0].Reason)
	}

	// 修复后重新扫描，清单应被清空。
	if err := os.Remove(broken); err != nil {
		t.Fatalf("删除坏包失败: %v", err)
	}
	if _, err := s.Scan(ctx, libID, Options{}); err != nil {
		t.Fatalf("二次扫描失败: %v", err)
	}
	fails, _ = st.ListScanFailures(ctx, libID, 10)
	if len(fails) != 0 {
		t.Fatalf("修复后失败清单 = %d 条，期望 0：%+v", len(fails), fails)
	}
}

func TestComicInfoRenameDropsEmptySeries(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comics")
	path := filepath.Join(root, "文件夹", "01.cbz")
	writeCBZWithInfo(t, path, 2, `<ComicInfo><Series>旧系列</Series></ComicInfo>`)

	s, st, libID := newScanner(t, root)
	ctx := context.Background()
	if _, err := s.Scan(ctx, libID, Options{}); err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}

	// 元数据改名后重新扫描：旧系列应被清掉，不留 0 卷的壳。
	writeCBZWithInfo(t, path, 2, `<ComicInfo><Series>改名后的新系列</Series></ComicInfo>`)
	if _, err := s.Scan(ctx, libID, Options{}); err != nil {
		t.Fatalf("二次扫描失败: %v", err)
	}

	series, err := st.ListSeries(ctx, libID, 60, 0)
	if err != nil {
		t.Fatalf("查询系列失败: %v", err)
	}
	if len(series) != 1 {
		t.Fatalf("系列数 = %d，期望 1（旧系列应被清理）: %+v", len(series), series)
	}
	if series[0].Title != "改名后的新系列" {
		t.Fatalf("系列名 = %q，期望 改名后的新系列", series[0].Title)
	}
}

// TestScanDropsUnsupportedBooks 验证旧版本登记过的未实现容器会被下架：
// 文件还在磁盘上，扫描的「缺失」判断不会命中，只能按格式清理。
func TestScanDropsUnsupportedBooks(t *testing.T) {
	root := filepath.Join(t.TempDir(), "comics")
	stale := filepath.Join(root, "系列D", "01.cbr")
	writeFile(t, stale, 64)
	writePDF(t, filepath.Join(root, "系列D", "02.pdf"), 1)

	s, st, libID := newScanner(t, root)
	ctx := context.Background()

	sr, err := st.UpsertSeries(ctx, libID, "系列D", "系列D", "")
	if err != nil {
		t.Fatalf("创建系列失败: %v", err)
	}
	if _, err := st.UpsertBook(ctx, store.Book{SeriesID: sr.ID, Path: stale, Format: "cbr", Size: 64}); err != nil {
		t.Fatalf("写入旧记录失败: %v", err)
	}

	res, err := s.Scan(ctx, libID, Options{})
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if res.Removed != 1 {
		t.Fatalf("下架数 = %d，期望 1：%+v", res.Removed, res)
	}
	if _, err := st.GetBookByPath(ctx, stale); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("CBR 记录仍在库里: err=%v", err)
	}
}
