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

func TestScanFailuresAPI(t *testing.T) {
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
	srv := New("test", Options{
		DataDir:   t.TempDir(),
		DB:        st,
		Libraries: library.New(st, []string{root}),
	})
	path := "/api/libraries/" + itoa(lib.ID) + "/failures"

	// 没扫描过：空清单。
	rec := do(t, srv, http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Failures []scanFailureView `json:"failures"`
		Total    int               `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if payload.Total != 0 || len(payload.Failures) != 0 {
		t.Fatalf("空清单异常: %+v", payload)
	}

	// 写入一条后能读回。
	if err := st.ReplaceScanFailures(ctx, lib.ID, []store.ScanFailure{
		{Path: filepath.Join(root, "坏包.cbz"), Reason: "读取压缩包失败: 不是 zip"},
	}); err != nil {
		t.Fatalf("写入失败清单失败: %v", err)
	}
	rec = do(t, srv, http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if payload.Total != 1 || len(payload.Failures) != 1 {
		t.Fatalf("清单异常: %+v", payload)
	}
	if payload.Failures[0].Reason != "读取压缩包失败: 不是 zip" {
		t.Fatalf("原因 = %q", payload.Failures[0].Reason)
	}
	if payload.Failures[0].CreatedAt.IsZero() {
		t.Fatal("时间字段缺失")
	}

	// 不存在的库与非法 ID。
	if rec := do(t, srv, http.MethodGet, "/api/libraries/9999/failures", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("未知库状态码 = %d，期望 404", rec.Code)
	}
	if rec := do(t, srv, http.MethodGet, "/api/libraries/abc/failures", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 ID 状态码 = %d，期望 400", rec.Code)
	}
}
