package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/library"
	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

func newTestServer(t *testing.T) (*Server, string) {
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
	return srv, root
}

func do(t *testing.T, srv *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	// 写接口会校验来源，这里统一按 JSON 客户端模拟。
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestLibrariesAPI(t *testing.T) {
	srv, root := newTestServer(t)
	prefix := GatewayPrefix

	// 列表：带网关前缀，验证前缀剥离后再路由。
	rec := do(t, srv, http.MethodGet, prefix+"/api/libraries", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("列表状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	var list struct {
		Libraries  []libraryView `json:"libraries"`
		Authorized []string      `json:"authorized"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("解析列表响应失败: %v", err)
	}
	if len(list.Authorized) != 1 || list.Authorized[0] != root {
		t.Fatalf("授权目录返回异常: %v", list.Authorized)
	}
	if len(list.Libraries) != 0 {
		t.Fatalf("初始库数 = %d，期望 0", len(list.Libraries))
	}

	// 新增：路径来自授权目录。
	rec = do(t, srv, http.MethodPost, prefix+"/api/libraries", `{"name":"漫画","path":"`+escapeJSON(root)+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建状态码 = %d，期望 201：%s", rec.Code, rec.Body.String())
	}
	var created libraryView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}
	if created.Name != "漫画" || created.ID == 0 {
		t.Fatalf("创建的库不符合预期: %+v", created)
	}

	// 重复创建：409。
	rec = do(t, srv, http.MethodPost, prefix+"/api/libraries", `{"path":"`+escapeJSON(root)+`"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("重复创建状态码 = %d，期望 409：%s", rec.Code, rec.Body.String())
	}

	// 未授权路径：403。
	outside := filepath.Join(t.TempDir(), "other")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	rec = do(t, srv, http.MethodPost, prefix+"/api/libraries", `{"path":"`+escapeJSON(outside)+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("未授权路径状态码 = %d，期望 403：%s", rec.Code, rec.Body.String())
	}

	// 删除：204，再删 404。
	rec = do(t, srv, http.MethodDelete, prefix+"/api/libraries/"+itoa(created.ID), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("删除状态码 = %d，期望 204：%s", rec.Code, rec.Body.String())
	}
	rec = do(t, srv, http.MethodDelete, prefix+"/api/libraries/"+itoa(created.ID), "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("重复删除状态码 = %d，期望 404：%s", rec.Code, rec.Body.String())
	}

	// 不带前缀（本机直连调试）同样可用。
	rec = do(t, srv, http.MethodGet, "/api/libraries", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("直连列表状态码 = %d，期望 200", rec.Code)
	}
}

// escapeJSON 让 Windows 路径里的反斜杠能安全嵌入 JSON 字符串。
func escapeJSON(s string) string {
	b, _ := json.Marshal(s)
	return strings.Trim(string(b), `"`)
}

func TestRenameLibraryAPI(t *testing.T) {
	srv, root := newTestServer(t)
	path := "/api/libraries"

	rec := do(t, srv, http.MethodPost, path, `{"name":"旧名","path":"`+escapeJSON(root)+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建状态码 = %d，期望 201：%s", rec.Code, rec.Body.String())
	}
	var created libraryView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}

	// 重命名成功，且只改名字不改根路径。
	rec = do(t, srv, http.MethodPatch, path+"/"+itoa(created.ID), `{"name":"  新名  "}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("重命名状态码 = %d，期望 204：%s", rec.Code, rec.Body.String())
	}
	lib, err := srv.opts.DB.GetLibrary(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("读取库失败: %v", err)
	}
	if lib.Name != "新名" || lib.RootPath != root {
		t.Fatalf("重命名结果 = %q / %q，期望 新名 / %q", lib.Name, lib.RootPath, root)
	}

	// 空名与超长名被拒绝。
	if rec := do(t, srv, http.MethodPatch, path+"/"+itoa(created.ID), `{"name":"   "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("空名状态码 = %d，期望 400", rec.Code)
	}
	long := strings.Repeat("长", maxLibraryNameRunes+1)
	if rec := do(t, srv, http.MethodPatch, path+"/"+itoa(created.ID), `{"name":"`+long+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("超长名状态码 = %d，期望 400", rec.Code)
	}
	// 不存在的库返回 404。
	if rec := do(t, srv, http.MethodPatch, path+"/9999", `{"name":"名字"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的库状态码 = %d，期望 404", rec.Code)
	}
}

// TestShelfLibraryFilter 验证多库时系列带库名，且能按库筛选。
func TestShelfLibraryFilter(t *testing.T) {
	rootA := filepath.Join(t.TempDir(), "a")
	rootB := filepath.Join(t.TempDir(), "b")
	for _, dir := range []string{rootA, rootB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
	}
	st, err := store.OpenInDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := New("test", Options{
		DataDir:   t.TempDir(),
		DB:        st,
		Libraries: library.New(st, []string{rootA, rootB}),
	})

	ctx := t.Context()
	libA, err := st.CreateLibrary(ctx, "主力库", rootA)
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	libB, err := st.CreateLibrary(ctx, "备份库", rootB)
	if err != nil {
		t.Fatalf("创建库失败: %v", err)
	}
	// 两个库里放同名系列，验证同名的库间隔离。
	for _, lib := range []*store.Library{libA, libB} {
		series, err := st.UpsertSeries(ctx, lib.ID, "海贼王", "海贼王", "")
		if err != nil {
			t.Fatalf("写入系列失败: %v", err)
		}
		// 书架只列有卷的系列。
		if _, err := st.UpsertBook(ctx, store.Book{
			SeriesID: series.ID, Path: filepath.Join(lib.RootPath, "海贼王", "01.cbz"),
			Format: "cbz", PageCount: 10,
		}); err != nil {
			t.Fatalf("写入卷失败: %v", err)
		}
	}

	var all struct {
		Series []seriesView `json:"series"`
		Total  int          `json:"total"`
	}
	rec := do(t, srv, http.MethodGet, "/api/shelf", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("书架状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &all); err != nil {
		t.Fatalf("解析书架失败: %v", err)
	}
	if all.Total != 2 || len(all.Series) != 2 {
		t.Fatalf("书架总数 = %d/%d，期望 2/2", all.Total, len(all.Series))
	}
	names := map[string]bool{}
	for _, s := range all.Series {
		names[s.LibraryName] = true
	}
	if !names["主力库"] || !names["备份库"] {
		t.Fatalf("系列未带库名: %+v", all.Series)
	}

	var onlyB struct {
		Series []seriesView `json:"series"`
		Total  int          `json:"total"`
	}
	rec = do(t, srv, http.MethodGet, "/api/shelf?library="+itoa(libB.ID), "")
	if err := json.Unmarshal(rec.Body.Bytes(), &onlyB); err != nil {
		t.Fatalf("解析筛选结果失败: %v", err)
	}
	if onlyB.Total != 1 || len(onlyB.Series) != 1 || onlyB.Series[0].LibraryName != "备份库" {
		t.Fatalf("按库筛选结果异常: %+v", onlyB.Series)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
