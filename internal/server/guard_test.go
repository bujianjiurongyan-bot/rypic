package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuardMutationsRejectsCrossSite(t *testing.T) {
	srv, _ := newTestServer(t)

	req := httptest.NewRequest(http.MethodPost, GatewayPrefix+"/api/cache/clear", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("跨站写请求状态码 = %d，期望 403", rec.Code)
	}

	// 读请求没有副作用，跨站页面也读不到响应，不做拦截。
	req = httptest.NewRequest(http.MethodGet, GatewayPrefix+"/api/libraries", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("跨站读请求状态码 = %d，期望 200", rec.Code)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q，期望 nosniff", got)
	}
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Fatalf("Cross-Origin-Resource-Policy = %q，期望 same-origin", got)
	}
}

func TestGuardMutationsAllowsTrustedClients(t *testing.T) {
	srv, _ := newTestServer(t)

	cases := []struct {
		name   string
		setter func(*http.Request)
		allow  bool
	}{
		{"同源浏览器", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }, true},
		{"同站浏览器", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, true},
		{"自定义头", func(r *http.Request) { r.Header.Set("X-Rypic-Request", "1") }, true},
		{"JSON 请求体", func(r *http.Request) { r.Header.Set("Content-Type", "application/json; charset=utf-8") }, true},
		{"无任何标识", func(*http.Request) {}, false},
		{"表单提交", func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, GatewayPrefix+"/api/cache/clear", nil)
		c.setter(req)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		blocked := rec.Code == http.StatusForbidden
		if blocked == c.allow {
			t.Errorf("%s：状态码 = %d，期望%s", c.name, rec.Code, map[bool]string{true: "放行", false: "拒绝"}[c.allow])
		}
	}
}

func TestAdminOnlyEndpoints(t *testing.T) {
	srv, root := newTestServer(t)
	body := `{"path":"` + strings.ReplaceAll(root, `\`, `\\`) + `"}`
	create := func(userID string, admin bool) int {
		req := httptest.NewRequest(http.MethodPost, GatewayPrefix+"/api/libraries", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Trim-Userid", userID)
		if admin {
			req.Header.Set("X-Trim-Isadmin", "true")
		} else {
			req.Header.Set("X-Trim-Isadmin", "false")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := create("1001", false); code != http.StatusForbidden {
		t.Fatalf("普通用户建库状态码 = %d，期望 403", code)
	}
	if code := create("1000", true); code != http.StatusCreated {
		t.Fatalf("管理员建库状态码 = %d，期望 201", code)
	}

	// 普通用户带 detail=1 也拿不到主机路径。
	req := httptest.NewRequest(http.MethodGet, GatewayPrefix+"/api/health?detail=1", nil)
	req.Header.Set("X-Trim-Userid", "1001")
	req.Header.Set("X-Trim-Isadmin", "false")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	payload := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if _, ok := payload["data_dir"]; ok {
		t.Fatal("普通用户不应拿到数据目录")
	}

	req = httptest.NewRequest(http.MethodGet, GatewayPrefix+"/api/health?detail=1", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "true")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	payload = map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if payload["data_dir"] == nil {
		t.Fatal("管理员带 detail=1 应拿到数据目录")
	}
}

func TestHealthAndEnvDetail(t *testing.T) {
	srv, _ := newTestServer(t)

	basic := map[string]any{}
	decodeBody(t, do(t, srv, http.MethodGet, "/api/health", ""), &basic)
	if _, ok := basic["data_dir"]; ok {
		t.Fatal("默认健康接口不应返回数据目录")
	}
	if _, ok := basic["pid"]; ok {
		t.Fatal("默认健康接口不应返回进程号")
	}
	if basic["version"] == nil {
		t.Fatal("健康接口应返回版本号")
	}

	detail := map[string]any{}
	decodeBody(t, do(t, srv, http.MethodGet, "/api/health?detail=1", ""), &detail)
	if detail["data_dir"] == nil || detail["pid"] == nil {
		t.Fatalf("detail=1 时应返回数据目录与进程号：%v", detail)
	}

	env := map[string]any{}
	decodeBody(t, do(t, srv, http.MethodGet, "/api/env", ""), &env)
	if _, ok := env["socket"]; ok {
		t.Fatal("默认环境接口不应返回 socket 路径")
	}
	if _, ok := env["app_dest"]; ok {
		t.Fatal("环境接口不应返回安装目录")
	}

	envDetail := map[string]any{}
	decodeBody(t, do(t, srv, http.MethodGet, "/api/env?detail=1", ""), &envDetail)
	if envDetail["socket"] == nil {
		t.Fatal("detail=1 时应返回 socket 路径")
	}
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
}
