package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/naming"
)

func newTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	s, err := OpenInDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, context.Background()
}

func TestOpenMigrateAndReopen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("首次打开失败: %v", err)
	}
	ctx := context.Background()
	v, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("读取结构版本失败: %v", err)
	}
	if v != 5 {
		t.Fatalf("结构版本 = %d，期望 5", v)
	}

	// 表齐全性：缺表会让后续 SELECT 报 no such table。
	for _, table := range []string{
		"library", "series", "book", "book_page", "progress",
		"bookmark", "tag", "book_tag", "scan_job", "setting", "scan_failure",
	} {
		if _, err := s.db.ExecContext(ctx, "SELECT 1 FROM "+table+" LIMIT 1"); err != nil {
			t.Fatalf("表 %s 不可用: %v", table, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}

	// 二次打开不应重复建表。
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("二次打开失败: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if v, _ := s2.SchemaVersion(ctx); v != 5 {
		t.Fatalf("二次打开结构版本 = %d，期望 5", v)
	}
}

func TestOpenNonASCIIPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "漫画库", "数据")
	s, err := OpenInDataDir(dir)
	if err != nil {
		t.Fatalf("中文路径打开失败: %v", err)
	}
	defer func() { _ = s.Close() }()
	if _, err := os.Stat(s.Path()); err != nil {
		t.Fatalf("数据库文件未创建: %v", err)
	}
}

func TestLibraryLifecycle(t *testing.T) {
	s, ctx := newTestStore(t)

	lib, err := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	if err != nil {
		t.Fatalf("新增库失败: %v", err)
	}
	if _, err := s.CreateLibrary(ctx, "重复", "/vol2/comics"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("重复路径应返回 ErrDuplicate，实际 %v", err)
	}

	list, err := s.ListLibraries(ctx)
	if err != nil {
		t.Fatalf("列出库失败: %v", err)
	}
	if len(list) != 1 || list[0].Name != "漫画" {
		t.Fatalf("库列表不符合预期: %+v", list)
	}

	got, err := s.GetLibrary(ctx, lib.ID)
	if err != nil {
		t.Fatalf("查询库失败: %v", err)
	}
	if got.RootPath != "/vol2/comics" || got.LastScanAt != nil {
		t.Fatalf("库内容不符合预期: %+v", got)
	}

	if err := s.TouchLibraryScanned(ctx, lib.ID, list[0].CreatedAt); err != nil {
		t.Fatalf("更新扫描时间失败: %v", err)
	}
	if got, _ := s.GetLibrary(ctx, lib.ID); got.LastScanAt == nil {
		t.Fatal("扫描时间未写入")
	}

	if err := s.DeleteLibrary(ctx, lib.ID); err != nil {
		t.Fatalf("删除库失败: %v", err)
	}
	if _, err := s.GetLibrary(ctx, lib.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound，实际 %v", err)
	}
	if err := s.DeleteLibrary(ctx, lib.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复删除应返回 ErrNotFound，实际 %v", err)
	}
}

func TestSeriesAndBookUpsert(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, err := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	if err != nil {
		t.Fatalf("新增库失败: %v", err)
	}

	series, err := s.UpsertSeries(ctx, lib.ID, "[作者A] 作品一", "作品一", "作者A")
	if err != nil {
		t.Fatalf("写入系列失败: %v", err)
	}
	// 同库同归一化标题应归并，作者留空时不覆盖已有值。
	again, err := s.UpsertSeries(ctx, lib.ID, "作品一 第2版", "作品一", "")
	if err != nil {
		t.Fatalf("二次写入系列失败: %v", err)
	}
	if again.ID != series.ID {
		t.Fatalf("系列未归并: %d != %d", again.ID, series.ID)
	}
	if again.Writer != "作者A" {
		t.Fatalf("作者被空值覆盖: %q", again.Writer)
	}
	if again.Title != "作品一 第2版" {
		t.Fatalf("标题未更新: %q", again.Title)
	}

	book, err := s.UpsertBook(ctx, Book{
		SeriesID: series.ID, Path: "/vol2/comics/作品一/01.pdf",
		Title: "01", Volume: "01", Size: 100, Mtime: 1000, Format: "pdf", PageCount: 20,
	})
	if err != nil {
		t.Fatalf("写入卷失败: %v", err)
	}
	// 同一路径再次扫描：ID 不变，页数更新。
	updated, err := s.UpsertBook(ctx, Book{
		SeriesID: series.ID, Path: book.Path,
		Size: 200, Mtime: 2000, Format: "pdf", PageCount: 22,
	})
	if err != nil {
		t.Fatalf("更新卷失败: %v", err)
	}
	if updated.ID != book.ID || updated.PageCount != 22 || updated.Size != 200 {
		t.Fatalf("卷更新结果不符合预期: %+v", updated)
	}
	if updated.Title != "01" || updated.Volume != "01" {
		t.Fatalf("空标题不应覆盖已有值: %+v", updated)
	}

	if _, err := s.GetBookByPath(ctx, book.Path); err != nil {
		t.Fatalf("按路径查询失败: %v", err)
	}
	if _, err := s.GetBookByPath(ctx, "/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的路径应返回 ErrNotFound，实际 %v", err)
	}

	books, err := s.ListBooksBySeries(ctx, series.ID)
	if err != nil || len(books) != 1 {
		t.Fatalf("卷列表异常: %v %d", err, len(books))
	}

	summaries, err := s.ListSeries(ctx, lib.ID, 60, 0)
	if err != nil {
		t.Fatalf("书架查询失败: %v", err)
	}
	if len(summaries) != 1 || summaries[0].BookCount != 1 || summaries[0].ReadBookCount != 0 {
		t.Fatalf("书架统计不符合预期: %+v", summaries)
	}
	if n, err := s.CountSeries(ctx, lib.ID); err != nil || n != 1 {
		t.Fatalf("系列统计异常: %v %d", err, n)
	}
	if n, err := s.CountBooks(ctx); err != nil || n != 1 {
		t.Fatalf("卷统计异常: %v %d", err, n)
	}
}

func TestPagesProgressAndCascade(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, _ := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	series, _ := s.UpsertSeries(ctx, lib.ID, "作品", "作品", "")
	book, err := s.UpsertBook(ctx, Book{SeriesID: series.ID, Path: "/vol2/comics/作品/01.pdf",
		Format: "pdf", PageCount: 3})
	if err != nil {
		t.Fatalf("写入卷失败: %v", err)
	}

	pages := []Page{
		{PageNo: 1, Offset: 100, Size: 10, Width: 800, Height: 1200, Type: "image"},
		{PageNo: 2, Offset: 110, Size: 20, Width: 800, Height: 1200, Type: "image"},
		{PageNo: 3, Offset: 130, Size: 30, Width: 800, Height: 1200, Type: "image"},
	}
	if err := s.ReplacePages(ctx, book.ID, pages); err != nil {
		t.Fatalf("写入页索引失败: %v", err)
	}
	// 覆盖写：旧页应被清空。
	if err := s.ReplacePages(ctx, book.ID, pages[:2]); err != nil {
		t.Fatalf("覆盖页索引失败: %v", err)
	}
	got, err := s.ListPages(ctx, book.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("页索引异常: %v %d", err, len(got))
	}
	if got[1].PageNo != 2 || got[1].Offset != 110 {
		t.Fatalf("页序或偏移错误: %+v", got[1])
	}

	if _, err := s.GetProgress(ctx, book.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未读应返回 ErrNotFound，实际 %v", err)
	}
	if err := s.SaveProgress(ctx, book.ID, 2, 0.66); err != nil {
		t.Fatalf("保存进度失败: %v", err)
	}
	if err := s.SaveProgress(ctx, book.ID, 3, 1.5); err != nil {
		t.Fatalf("再次保存进度失败: %v", err)
	}
	p, err := s.GetProgress(ctx, book.ID)
	if err != nil {
		t.Fatalf("读取进度失败: %v", err)
	}
	if p.Page != 3 || p.Percent != 1 {
		t.Fatalf("进度未更新或未裁剪: %+v", p)
	}

	// 读到一半的卷会出现在「继续阅读」；进度被推到 100% 后应当消失。
	if err := s.SaveProgress(ctx, book.ID, 2, 0.66); err != nil {
		t.Fatalf("保存半程进度失败: %v", err)
	}
	reading, err := s.ListContinueReading(ctx, 5)
	if err != nil || len(reading) != 1 {
		t.Fatalf("继续阅读异常: %v %d", err, len(reading))
	}
	if reading[0].BookID != book.ID || reading[0].SeriesTitle != "作品" {
		t.Fatalf("继续阅读内容错误: %+v", reading[0])
	}

	// 读完的卷不该再占着「继续阅读」。
	if err := s.SaveProgress(ctx, book.ID, 3, 1); err != nil {
		t.Fatalf("保存读完进度失败: %v", err)
	}
	if left, err := s.ListContinueReading(ctx, 5); err != nil || len(left) != 0 {
		t.Fatalf("读完仍出现在继续阅读: %v %d", err, len(left))
	}

	// 删除库应级联清空系列、卷、页、进度。
	if err := s.DeleteLibrary(ctx, lib.ID); err != nil {
		t.Fatalf("删除库失败: %v", err)
	}
	if n, _ := s.CountBooks(ctx); n != 0 {
		t.Fatalf("级联删除后仍有 %d 卷", n)
	}
	if left, _ := s.ListPages(ctx, book.ID); len(left) != 0 {
		t.Fatalf("级联删除后仍有 %d 页索引", len(left))
	}
	if _, err := s.GetProgress(ctx, book.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("级联删除后进度应消失，实际 %v", err)
	}
}

func TestBookmarkSettingAndScanJob(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, _ := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	series, _ := s.UpsertSeries(ctx, lib.ID, "作品", "作品", "")
	book, _ := s.UpsertBook(ctx, Book{SeriesID: series.ID, Path: "/vol2/comics/作品/01.pdf"})

	bm, err := s.AddBookmark(ctx, book.ID, 5, "看到这里")
	if err != nil {
		t.Fatalf("添加书签失败: %v", err)
	}
	if _, err := s.AddBookmark(ctx, book.ID, 5, "重复"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("同页重复书签应返回 ErrDuplicate，实际 %v", err)
	}
	list, err := s.ListBookmarks(ctx, book.ID)
	if err != nil || len(list) != 1 || list[0].Note != "看到这里" {
		t.Fatalf("书签列表异常: %v %+v", err, list)
	}
	if err := s.DeleteBookmark(ctx, bm.ID); err != nil {
		t.Fatalf("删除书签失败: %v", err)
	}
	if err := s.DeleteBookmark(ctx, bm.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复删除应返回 ErrNotFound，实际 %v", err)
	}

	if v, err := s.Setting(ctx, SettingReadingDirection); err != nil || v != "" {
		t.Fatalf("未设置时应返回空串: %v %q", err, v)
	}
	if err := s.SetSetting(ctx, SettingReadingDirection, "rtl"); err != nil {
		t.Fatalf("写入设置失败: %v", err)
	}
	if err := s.SetSetting(ctx, SettingReadingDirection, "ltr"); err != nil {
		t.Fatalf("更新设置失败: %v", err)
	}
	if v, _ := s.Setting(ctx, SettingReadingDirection); v != "ltr" {
		t.Fatalf("设置未更新: %q", v)
	}

	job, err := s.CreateScanJob(ctx, lib.ID)
	if err != nil {
		t.Fatalf("创建扫描任务失败: %v", err)
	}
	job.Total, job.Done, job.Current = 10, 4, "作品/01.pdf"
	if err := s.UpdateScanJob(ctx, *job); err != nil {
		t.Fatalf("更新扫描任务失败: %v", err)
	}
	if got, err := s.LatestScanJob(ctx, lib.ID); err != nil || got.Done != 4 || got.Current != "作品/01.pdf" {
		t.Fatalf("扫描任务内容异常: %v %+v", err, got)
	}

	// 模拟应用重启：running 任务应被标记失败。
	if n, err := s.MarkInterruptedScans(ctx); err != nil || n != 1 {
		t.Fatalf("清理中断任务失败: %v %d", err, n)
	}
	if got, _ := s.GetScanJob(ctx, job.ID); got.Status != ScanStatusFailed {
		t.Fatalf("中断任务状态未更新: %q", got.Status)
	}
}

// TestMigrateFromV1 模拟线上库从 v1 升级到 v2（新增 hidden 列）。
func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	raw, err := migrationFS.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatalf("读取迁移脚本失败: %v", err)
	}

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	if _, err := db.Exec(string(raw) + "\nPRAGMA user_version = 1;"); err != nil {
		t.Fatalf("建立 v1 结构失败: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatalf("升级打开失败: %v", err)
	}
	defer func() { _ = s.Close() }()

	ctx := context.Background()
	if v, _ := s.SchemaVersion(ctx); v != 5 {
		t.Fatalf("升级后版本 = %d，期望 5", v)
	}
	// hidden 列可用即说明 ALTER 成功。
	if err := s.HideSeries(ctx, 1, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hidden 列不可用: %v", err)
	}
}

func TestHideSeries(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, _ := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	series, err := s.UpsertSeries(ctx, lib.ID, "作品", "作品", "")
	if err != nil {
		t.Fatalf("写入系列失败: %v", err)
	}

	if list, total, _ := s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID}); total != 1 || len(list) != 1 {
		t.Fatalf("初始书架异常: %d %d", total, len(list))
	}

	if err := s.HideSeries(ctx, series.ID, true); err != nil {
		t.Fatalf("隐藏失败: %v", err)
	}
	if _, total, _ := s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID}); total != 0 {
		t.Fatalf("隐藏后书架仍有 %d 个", total)
	}
	if hidden, err := s.ListHiddenSeries(ctx, lib.ID); err != nil || len(hidden) != 1 {
		t.Fatalf("隐藏列表异常: %v %d", err, len(hidden))
	}

	if err := s.HideSeries(ctx, series.ID, false); err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	if _, total, _ := s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID}); total != 1 {
		t.Fatalf("恢复后书架 %d 个", total)
	}
	if err := s.HideSeries(ctx, 9999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的系列应返回 ErrNotFound，实际 %v", err)
	}
}

func TestListShelfSearchSortPaging(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, _ := s.CreateLibrary(ctx, "漫画", "/vol2/comics")

	for _, item := range []struct{ title, writer string }{
		{"B 作品", "作者X"},
		{"A 作品", ""},
		{"Ｃ 作品", ""}, // 全角，用来验证归一化
	} {
		if _, err := s.UpsertSeries(ctx, lib.ID, item.title, naming.Normalize(item.title), item.writer); err != nil {
			t.Fatalf("写入系列失败: %v", err)
		}
	}

	// 默认：全部 3 个。
	list, total, err := s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID, Limit: 60})
	if err != nil || total != 3 || len(list) != 3 {
		t.Fatalf("默认查询异常: %v total=%d len=%d", err, total, len(list))
	}

	// 标题排序：A、B、C（C 是全角，归一化后是 c）。
	list, _, err = s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID, Sort: "title"})
	if err != nil {
		t.Fatalf("标题排序失败: %v", err)
	}
	if list[0].Title != "A 作品" || list[1].Title != "B 作品" {
		t.Fatalf("标题排序不符合预期: %+v", list)
	}

	// 搜索作者。
	list, total, err = s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID, Keyword: "作者x"})
	if err != nil || total != 1 || len(list) != 1 || list[0].Title != "B 作品" {
		t.Fatalf("按作者搜索异常: %v total=%d %+v", err, total, list)
	}

	// 搜索标题：全角输入应命中半角存储。
	list, total, err = s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID, Keyword: "c 作品"})
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("归一化搜索异常: %v total=%d %+v", err, total, list)
	}

	// 分页。
	page1, total, err := s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID, Limit: 2, Offset: 0})
	if err != nil || total != 3 || len(page1) != 2 {
		t.Fatalf("第一页异常: %v total=%d len=%d", err, total, len(page1))
	}
	page2, _, err := s.ListShelf(ctx, ShelfQuery{LibraryID: lib.ID, Limit: 2, Offset: 2})
	if err != nil || len(page2) != 1 {
		t.Fatalf("第二页异常: %v len=%d", err, len(page2))
	}
	if page1[0].ID == page2[0].ID {
		t.Fatal("分页出现了重复项")
	}
}

func TestScanFailures(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, err := s.CreateLibrary(ctx, "漫画", "/tmp/comics")
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}

	if n, err := s.CountScanFailures(ctx, lib.ID); err != nil || n != 0 {
		t.Fatalf("初始失败数 = %d, err=%v，期望 0", n, err)
	}

	first := []ScanFailure{
		{Path: "/tmp/comics/b.cbz", Reason: "读取压缩包失败"},
		{Path: "/tmp/comics/a.pdf", Reason: "解析 PDF 失败"},
	}
	if err := s.ReplaceScanFailures(ctx, lib.ID, first); err != nil {
		t.Fatalf("写入失败清单失败: %v", err)
	}
	if n, _ := s.CountScanFailures(ctx, lib.ID); n != 2 {
		t.Fatalf("失败数 = %d，期望 2", n)
	}
	got, err := s.ListScanFailures(ctx, lib.ID, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("读取失败清单异常: %v len=%d", err, len(got))
	}
	// 按路径排序，便于稳定展示。
	if got[0].Path != "/tmp/comics/a.pdf" || got[1].Path != "/tmp/comics/b.cbz" {
		t.Fatalf("排序异常: %+v", got)
	}
	if got[0].CreatedAt.IsZero() {
		t.Fatal("时间字段未填充")
	}

	// 再次扫描时整批替换，不应保留旧记录。
	second := []ScanFailure{{Path: "/tmp/comics/c.zip", Reason: "ComicInfo.xml 内容无法解析"}}
	if err := s.ReplaceScanFailures(ctx, lib.ID, second); err != nil {
		t.Fatalf("替换失败清单失败: %v", err)
	}
	got, _ = s.ListScanFailures(ctx, lib.ID, 10)
	if len(got) != 1 || got[0].Path != "/tmp/comics/c.zip" {
		t.Fatalf("替换后异常: %+v", got)
	}

	// 空清单等于清空。
	if err := s.ReplaceScanFailures(ctx, lib.ID, nil); err != nil {
		t.Fatalf("清空失败清单失败: %v", err)
	}
	if n, _ := s.CountScanFailures(ctx, lib.ID); n != 0 {
		t.Fatalf("清空后失败数 = %d，期望 0", n)
	}

	// 删除库时级联清理。
	if err := s.ReplaceScanFailures(ctx, lib.ID, second); err != nil {
		t.Fatalf("重新写入失败: %v", err)
	}
	if err := s.DeleteLibrary(ctx, lib.ID); err != nil {
		t.Fatalf("删除库失败: %v", err)
	}
	if n, _ := s.CountScanFailures(ctx, lib.ID); n != 0 {
		t.Fatalf("级联删除后失败数 = %d，期望 0", n)
	}
}

func TestSeriesFavoriteAndBookRead(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, err := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	series, err := s.UpsertSeries(ctx, lib.ID, "作品A", "作品a", "")
	if err != nil {
		t.Fatalf("写入系列失败: %v", err)
	}
	if series.Favorite {
		t.Fatal("新系列不应默认收藏")
	}

	// 收藏后可被「只看收藏」筛出来。
	if err := s.SetSeriesFavorite(ctx, series.ID, true); err != nil {
		t.Fatalf("收藏失败: %v", err)
	}
	got, err := s.GetSeries(ctx, series.ID)
	if err != nil || !got.Favorite {
		t.Fatalf("收藏状态未保存: %v %+v", err, got)
	}
	list, total, err := s.ListShelf(ctx, ShelfQuery{OnlyFav: true})
	if err != nil || total != 1 || len(list) != 1 || !list[0].Favorite {
		t.Fatalf("收藏筛选异常: %v total=%d list=%+v", err, total, list)
	}
	if err := s.SetSeriesFavorite(ctx, series.ID, false); err != nil {
		t.Fatalf("取消收藏失败: %v", err)
	}
	if _, total, _ := s.ListShelf(ctx, ShelfQuery{OnlyFav: true}); total != 0 {
		t.Fatalf("取消收藏后仍有 %d 个", total)
	}
	if err := s.SetSeriesFavorite(ctx, 99999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("收藏不存在的系列应返回 ErrNotFound，实际 %v", err)
	}

	// 标记已读 = 进度推到最后一页。多卷系列只读完一卷时仍留在书架。
	b1, err := s.UpsertBook(ctx, Book{SeriesID: series.ID, Path: "/vol2/comics/作品A/01", Format: "images", PageCount: 5})
	if err != nil {
		t.Fatalf("写入卷失败: %v", err)
	}
	b2, err := s.UpsertBook(ctx, Book{SeriesID: series.ID, Path: "/vol2/comics/作品A/02", Format: "images", PageCount: 3})
	if err != nil {
		t.Fatalf("写入第二卷失败: %v", err)
	}
	if err := s.SetBookRead(ctx, b1.ID, true); err != nil {
		t.Fatalf("标记已读失败: %v", err)
	}
	p, err := s.GetProgress(ctx, b1.ID)
	if err != nil || p.Page != 5 || p.Percent != 1 {
		t.Fatalf("已读进度不对: %v %+v", err, p)
	}
	list, total, err = s.ListShelf(ctx, ShelfQuery{})
	if err != nil || total != 1 || len(list) != 1 || list[0].ReadBookCount != 1 {
		t.Fatalf("只读一卷不应归档: %v total=%d %+v", err, total, list)
	}

	// 标记未读把进度清掉，书架上的已读数归零。
	if err := s.SetBookRead(ctx, b1.ID, false); err != nil {
		t.Fatalf("标记未读失败: %v", err)
	}
	if _, err := s.GetProgress(ctx, b1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("标记未读后应无进度，实际 %v", err)
	}
	if list, total, err = s.ListShelf(ctx, ShelfQuery{}); err != nil || total != 1 || list[0].ReadBookCount != 0 {
		t.Fatalf("标记未读后已读数异常: %v total=%d %+v", err, total, list)
	}

	// 全部卷读完 → 系列自动归档，从书架移出并能在设置里找回。
	if err := s.SetBookRead(ctx, b1.ID, true); err != nil {
		t.Fatalf("标记已读失败: %v", err)
	}
	if err := s.SetBookRead(ctx, b2.ID, true); err != nil {
		t.Fatalf("标记第二卷已读失败: %v", err)
	}
	if _, total, err = s.ListShelf(ctx, ShelfQuery{}); err != nil || total != 0 {
		t.Fatalf("全部读完应归档: %v total=%d", err, total)
	}
	hidden, err := s.ListHiddenSeries(ctx, lib.ID)
	if err != nil || len(hidden) != 1 || hidden[0].ID != series.ID {
		t.Fatalf("归档的系列应在已隐藏列表: %v %+v", err, hidden)
	}
	if err := s.HideSeries(ctx, series.ID, false); err != nil {
		t.Fatalf("恢复系列失败: %v", err)
	}
	if _, total, err = s.ListShelf(ctx, ShelfQuery{}); err != nil || total != 1 {
		t.Fatalf("恢复后系列应回到书架: %v total=%d", err, total)
	}

	// 收藏过的系列读完不归档：收藏就是留着。
	fav, err := s.UpsertSeries(ctx, lib.ID, "作品B", "作品b", "")
	if err != nil {
		t.Fatalf("写入收藏系列失败: %v", err)
	}
	if err := s.SetSeriesFavorite(ctx, fav.ID, true); err != nil {
		t.Fatalf("收藏失败: %v", err)
	}
	favBook, err := s.UpsertBook(ctx, Book{SeriesID: fav.ID, Path: "/vol2/comics/作品B/01", Format: "images", PageCount: 2})
	if err != nil {
		t.Fatalf("写入收藏系列的卷失败: %v", err)
	}
	if err := s.SetBookRead(ctx, favBook.ID, true); err != nil {
		t.Fatalf("标记收藏系列已读失败: %v", err)
	}
	if _, total, err = s.ListShelf(ctx, ShelfQuery{}); err != nil || total != 2 {
		t.Fatalf("收藏系列读完应留在书架: %v total=%d", err, total)
	}

	// 单卷系列（未收藏）标为已读即刻归档。
	one, err := s.UpsertSeries(ctx, lib.ID, "作品C", "作品c", "")
	if err != nil {
		t.Fatalf("写入单卷系列失败: %v", err)
	}
	oneBook, err := s.UpsertBook(ctx, Book{SeriesID: one.ID, Path: "/vol2/comics/作品C/01", Format: "images", PageCount: 4})
	if err != nil {
		t.Fatalf("写入单卷失败: %v", err)
	}
	if err := s.SetBookRead(ctx, oneBook.ID, true); err != nil {
		t.Fatalf("标记单卷已读失败: %v", err)
	}
	if _, total, err = s.ListShelf(ctx, ShelfQuery{}); err != nil || total != 2 {
		t.Fatalf("单卷读完应归档: %v total=%d", err, total)
	}

	if err := s.SetBookRead(ctx, 99999, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("标记不存在的卷应返回 ErrNotFound，实际 %v", err)
	}
}

func TestListShelfTitleSortPinyin(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, err := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	titles := []string{"张三", "李四", "阿呆", "B 组", "2 卷", "10 卷"}
	for _, title := range titles {
		if _, err := s.UpsertSeries(ctx, lib.ID, title, naming.Normalize(title), ""); err != nil {
			t.Fatalf("写入系列失败: %v", err)
		}
	}
	list, _, err := s.ListShelf(ctx, ShelfQuery{Sort: "title"})
	if err != nil {
		t.Fatalf("查询书架失败: %v", err)
	}
	want := []string{"2 卷", "10 卷", "B 组", "阿呆", "李四", "张三"}
	if len(list) != len(want) {
		t.Fatalf("标题排序数量 = %d，期望 %d", len(list), len(want))
	}
	for i := range want {
		if list[i].Title != want[i] {
			got := make([]string, 0, len(list))
			for _, item := range list {
				got = append(got, item.Title)
			}
			t.Fatalf("标题排序 = %v，期望 %v", got, want)
		}
	}
}

func TestBackfillSortKeys(t *testing.T) {
	s, ctx := newTestStore(t)
	lib, err := s.CreateLibrary(ctx, "漫画", "/vol2/comics")
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	series, err := s.UpsertSeries(ctx, lib.ID, "张三", "张三", "")
	if err != nil {
		t.Fatalf("写入系列失败: %v", err)
	}
	// 模拟旧版本数据：列存在但键是空的。
	if _, err := s.db.ExecContext(ctx, `UPDATE series SET sort_key = ''`); err != nil {
		t.Fatalf("清空排序键失败: %v", err)
	}
	if err := s.backfillSortKeys(ctx); err != nil {
		t.Fatalf("回填排序键失败: %v", err)
	}
	var key string
	if err := s.db.QueryRowContext(ctx,
		`SELECT sort_key FROM series WHERE id = ?`, series.ID).Scan(&key); err != nil {
		t.Fatalf("读取排序键失败: %v", err)
	}
	if key != naming.SortKey("张三") {
		t.Fatalf("回填结果 = %q，期望 %q", key, naming.SortKey("张三"))
	}
}
