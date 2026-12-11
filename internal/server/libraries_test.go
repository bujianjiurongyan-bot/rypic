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
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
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

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
