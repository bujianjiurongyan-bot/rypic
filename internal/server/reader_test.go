package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/library"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

// newReaderServer 准备一个带库、系列与一卷的测试服务。
func newReaderServer(t *testing.T) (*Server, *store.Store, *store.Book) {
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

	ctx := context.Background()
	lib, err := st.CreateLibrary(ctx, "漫画", root)
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	series, err := st.UpsertSeries(ctx, lib.ID, "长条漫", "长条漫", "")
	if err != nil {
		t.Fatalf("创建系列失败: %v", err)
	}
	book, err := st.UpsertBook(ctx, store.Book{
		SeriesID: series.ID, Path: filepath.Join(root, "strip.cbz"),
		Title: "第一话", Format: "cbz", PageCount: 12,
	})
	if err != nil {
		t.Fatalf("写入卷失败: %v", err)
	}

	srv := New("test", Options{
		DataDir:   t.TempDir(),
		DB:        st,
		Libraries: library.New(st, []string{root}),
	})
	return srv, st, book
}

func bookViewOf(t *testing.T, srv *Server, id int64) bookView {
	t.Helper()
	rec := do(t, srv, http.MethodGet, "/api/books/"+itoa(id), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("详情状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	var view bookView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("解析详情失败: %v", err)
	}
	return view
}

func TestBookMode(t *testing.T) {
	srv, _, book := newReaderServer(t)
	path := "/api/books/" + itoa(book.ID) + "/mode"

	// 没设置过时返回空，由前端按首屏比例判断（长条漫自动进滚读）。
	if view := bookViewOf(t, srv, book.ID); view.Mode != "" {
		t.Fatalf("默认模式 = %q，期望空", view.Mode)
	}

	// 切到条漫连续。
	rec := do(t, srv, http.MethodPut, path, `{"mode":"scroll"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("切换状态码 = %d，期望 204：%s", rec.Code, rec.Body.String())
	}
	if view := bookViewOf(t, srv, book.ID); view.Mode != modeScroll {
		t.Fatalf("切换后模式 = %q，期望 scroll", view.Mode)
	}

	// 非法值被拒绝，且不影响已保存的模式。
	rec = do(t, srv, http.MethodPut, path, `{"mode":"double"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法模式状态码 = %d，期望 400", rec.Code)
	}
	if view := bookViewOf(t, srv, book.ID); view.Mode != modeScroll {
		t.Fatalf("非法请求后模式 = %q，期望仍为 scroll", view.Mode)
	}

	// 方向与模式互不干扰。
	rec = do(t, srv, http.MethodPut, "/api/books/"+itoa(book.ID)+"/direction", `{"direction":"ltr"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("方向状态码 = %d，期望 204：%s", rec.Code, rec.Body.String())
	}
	view := bookViewOf(t, srv, book.ID)
	if view.Direction != "ltr" || view.Mode != modeScroll {
		t.Fatalf("方向/模式 = %q/%q，期望 ltr/scroll", view.Direction, view.Mode)
	}

	// 切回单页。
	rec = do(t, srv, http.MethodPut, path, `{"mode":"single"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("切回状态码 = %d，期望 204", rec.Code)
	}
	if view := bookViewOf(t, srv, book.ID); view.Mode != modeSingle {
		t.Fatalf("切回后模式 = %q，期望 single", view.Mode)
	}
}

func TestFavoriteAndReadAPI(t *testing.T) {
	srv, _, book := newReaderServer(t)
	seriesPath := "/api/series/" + itoa(book.SeriesID) + "/favorite"

	// 收藏：204，书架与详情都能看到标记。
	if rec := do(t, srv, http.MethodPost, seriesPath, `{"favorite":true}`); rec.Code != http.StatusNoContent {
		t.Fatalf("收藏状态码 = %d，期望 204：%s", rec.Code, rec.Body.String())
	}
	var shelf struct {
		Series []seriesView `json:"series"`
		Total  int          `json:"total"`
	}
	rec := do(t, srv, http.MethodGet, "/api/shelf?favorite=1", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &shelf); err != nil {
		t.Fatalf("解析收藏书架失败: %v", err)
	}
	if shelf.Total != 1 || !shelf.Series[0].Favorite {
		t.Fatalf("收藏筛选异常: %+v", shelf)
	}
	var detail struct {
		Series struct {
			Favorite bool `json:"favorite"`
		} `json:"series"`
	}
	rec = do(t, srv, http.MethodGet, "/api/series/"+itoa(book.SeriesID), "")
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("解析系列详情失败: %v", err)
	}
	if !detail.Series.Favorite {
		t.Fatal("系列详情未返回收藏状态")
	}

	// 取消收藏后筛选为空。
	if rec := do(t, srv, http.MethodPost, seriesPath, `{"favorite":false}`); rec.Code != http.StatusNoContent {
		t.Fatalf("取消收藏状态码 = %d，期望 204", rec.Code)
	}
	rec = do(t, srv, http.MethodGet, "/api/shelf?favorite=1", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &shelf); err != nil || shelf.Total != 0 {
		t.Fatalf("取消收藏后仍有结果: %v %+v", err, shelf)
	}

	// 标记已读：进度推到最后一页，详情里 read=true。
	readPath := "/api/books/" + itoa(book.ID) + "/read"
	if rec := do(t, srv, http.MethodPost, readPath, `{"read":true}`); rec.Code != http.StatusNoContent {
		t.Fatalf("标记已读状态码 = %d，期望 204：%s", rec.Code, rec.Body.String())
	}
	view := bookViewOf(t, srv, book.ID)
	if !view.Read || view.Page != view.PageCount || view.Percent < 0.99 {
		t.Fatalf("已读状态不对: %+v", view)
	}

	// 单卷系列读完就归档：书架不再有它，设置页的已隐藏列表里能查到。
	rec = do(t, srv, http.MethodGet, "/api/shelf", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &shelf); err != nil || shelf.Total != 0 {
		t.Fatalf("读完应从书架移出: %v %+v", err, shelf)
	}
	var hidden struct {
		Series []seriesView `json:"series"`
	}
	rec = do(t, srv, http.MethodGet, "/api/series/hidden", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &hidden); err != nil || len(hidden.Series) != 1 {
		t.Fatalf("已隐藏列表异常: %v %+v", err, hidden.Series)
	}
	// 恢复后重新出现在书架。
	if rec := do(t, srv, http.MethodPost, "/api/series/"+itoa(book.SeriesID)+"/hidden", `{"hidden":false}`); rec.Code != http.StatusNoContent {
		t.Fatalf("恢复系列状态码 = %d，期望 204", rec.Code)
	}
	if rec = do(t, srv, http.MethodGet, "/api/shelf", ""); json.Unmarshal(rec.Body.Bytes(), &shelf) != nil || shelf.Total != 1 {
		t.Fatalf("恢复后应回到书架: %+v", shelf)
	}

	// 标记未读：进度被清掉。
	if rec := do(t, srv, http.MethodPost, readPath, `{"read":false}`); rec.Code != http.StatusNoContent {
		t.Fatalf("标记未读状态码 = %d，期望 204", rec.Code)
	}
	if view := bookViewOf(t, srv, book.ID); view.Read || view.Page != 0 {
		t.Fatalf("未读状态不对: %+v", view)
	}

	// 不存在的 ID 返回 404。
	if rec := do(t, srv, http.MethodPost, "/api/series/99999/favorite", `{"favorite":true}`); rec.Code != http.StatusNotFound {
		t.Fatalf("收藏不存在的系列 = %d，期望 404", rec.Code)
	}
	if rec := do(t, srv, http.MethodPost, "/api/books/99999/read", `{"read":true}`); rec.Code != http.StatusNotFound {
		t.Fatalf("标记不存在的卷 = %d，期望 404", rec.Code)
	}
}
