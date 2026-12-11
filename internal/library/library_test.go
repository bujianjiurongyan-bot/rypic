package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitee.com/bujianjiurongyan/rypic/internal/store"
)

func newManager(t *testing.T) (*Manager, string, context.Context) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "comics")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}
	st, err := store.OpenInDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st, []string{root}), root, context.Background()
}

func TestParseAuthorized(t *testing.T) {
	base := t.TempDir()
	a := filepath.Join(base, "漫画")
	b := filepath.Join(base, "books")

	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"空串", "  ", nil},
		{"冒号分隔", a + string(os.PathListSeparator) + b, []string{a, b}},
		{"换行分隔", a + "\n" + b + "\n", []string{a, b}},
		{"JSON 数组", `["` + filepath.ToSlash(a) + `","` + filepath.ToSlash(b) + `"]`, []string{a, b}},
		{"重复与相对路径", a + string(os.PathListSeparator) + a + string(os.PathListSeparator) + "relative/dir", []string{a}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseAuthorized(c.raw)
			if len(got) != len(c.want) {
				t.Fatalf("解析结果 %v，期望 %v", got, c.want)
			}
			for i := range got {
				if filepath.Clean(got[i]) != filepath.Clean(c.want[i]) {
					t.Fatalf("第 %d 项 %q，期望 %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestAllowed(t *testing.T) {
	m, root, _ := newManager(t)

	allowed := []string{
		root,
		filepath.Join(root, "作品一"),
		filepath.Join(root, "作品一", "第01卷"),
	}
	for _, p := range allowed {
		if !m.Allowed(p) {
			t.Fatalf("应允许: %s", p)
		}
	}

	denied := []string{
		root + "2",                             // 前缀相同的兄弟目录
		filepath.Join(root, "..", "secret"),    // 目录穿越
		filepath.Dir(root),                     // 上级目录
		"relative/path",                        // 相对路径
		filepath.Join(root, "..", "..", "etc"), // 多级穿越
	}
	for _, p := range denied {
		if m.Allowed(p) {
			t.Fatalf("应拒绝: %s", p)
		}
	}
}

func TestAddValidation(t *testing.T) {
	m, root, ctx := newManager(t)

	if _, err := m.Add(ctx, "", "  "); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("空路径应返回 ErrInvalidPath，实际 %v", err)
	}
	if _, err := m.Add(ctx, "", "relative/dir"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("相对路径应返回 ErrInvalidPath，实际 %v", err)
	}
	if _, err := m.Add(ctx, "", t.TempDir()); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("未授权路径应返回 ErrNotAllowed，实际 %v", err)
	}

	file := filepath.Join(root, "notadir.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("创建测试文件失败: %v", err)
	}
	if _, err := m.Add(ctx, "", file); !errors.Is(err, ErrNotDirectory) {
		t.Fatalf("普通文件应返回 ErrNotDirectory，实际 %v", err)
	}

	// 合法目录：名称缺省取目录名。
	sub := filepath.Join(root, "漫画")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	lib, err := m.Add(ctx, "  ", sub)
	if err != nil {
		t.Fatalf("登记库失败: %v", err)
	}
	if lib.Name != "漫画" {
		t.Fatalf("默认名称 = %q，期望 漫画", lib.Name)
	}
	if _, err := m.Add(ctx, "重复", sub); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("重复登记应返回 ErrDuplicate，实际 %v", err)
	}

	list, err := m.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("库列表异常: %v %d", err, len(list))
	}
	if err := m.Remove(ctx, lib.ID); err != nil {
		t.Fatalf("删除库失败: %v", err)
	}
	if err := m.Remove(ctx, lib.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("重复删除应返回 ErrNotFound，实际 %v", err)
	}
}

func TestOpenReadOnly(t *testing.T) {
	m, root, _ := newManager(t)

	inside := filepath.Join(root, "01.pdf")
	if err := os.WriteFile(inside, []byte("pdf"), 0o644); err != nil {
		t.Fatalf("写入测试文件失败: %v", err)
	}
	f, err := m.OpenReadOnly(inside)
	if err != nil {
		t.Fatalf("读取授权目录内文件失败: %v", err)
	}
	_ = f.Close()

	outside := filepath.Join(t.TempDir(), "secret.pdf")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatalf("写入测试文件失败: %v", err)
	}
	if _, err := m.OpenReadOnly(outside); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("授权目录外应返回 ErrNotAllowed，实际 %v", err)
	}
}
