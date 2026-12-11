package archive

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func writeZip(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.cbz")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("创建条目失败: %v", err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("写入条目失败: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭压缩包失败: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写入压缩包失败: %v", err)
	}
	return path
}

func TestListNaturalOrder(t *testing.T) {
	path := writeZip(t, map[string][]byte{
		"001.jpg":          []byte("a"),
		"2.jpg":            []byte("b"),
		"10.jpg":           []byte("c"),
		".DS_Store":        []byte("x"),
		"__MACOSX/._1.jpg": []byte("x"),
		"Thumbs.db":        []byte("x"),
		"sub/020.png":      []byte("d"),
	})

	entries, err := List(path)
	if err != nil {
		t.Fatalf("列条目失败: %v", err)
	}
	want := []string{"001.jpg", "2.jpg", "10.jpg", "sub/020.png"}
	if len(entries) != len(want) {
		t.Fatalf("条目数 = %d，期望 %d：%+v", len(entries), len(want), entries)
	}
	for i, w := range want {
		if entries[i].Name != w {
			t.Fatalf("第 %d 项 = %q，期望 %q（顺序 %+v）", i, entries[i].Name, w, entries)
		}
	}
	if n, err := Count(path); err != nil || n != 4 {
		t.Fatalf("Count = %d, err=%v", n, err)
	}
}

func TestReadEntry(t *testing.T) {
	payload := []byte("fake-jpeg-bytes")
	path := writeZip(t, map[string][]byte{"001.jpg": payload})

	data, err := Read(path, "001.jpg")
	if err != nil {
		t.Fatalf("读取条目失败: %v", err)
	}
	if !bytes.Equal(data, payload) {
		t.Fatalf("内容不一致: %q", data)
	}
	if _, err := Read(path, "nope.jpg"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("不存在的条目应返回 ErrEntryNotFound，实际 %v", err)
	}
}

// TestGBKFilename 验证非 UTF-8 文件名能按 GB18030 解码。
func TestGBKFilename(t *testing.T) {
	gbk, err := simplifiedchinese.GB18030.NewEncoder().String("第01话.jpg")
	if err != nil {
		t.Fatalf("编码 GBK 失败: %v", err)
	}
	path := writeZip(t, map[string][]byte{gbk: []byte("x")})

	entries, err := List(path)
	if err != nil {
		t.Fatalf("列条目失败: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "第01话.jpg" {
		t.Fatalf("GBK 文件名解码失败: %+v", entries)
	}
}

func TestNaturalLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"2.jpg", "10.jpg", true},
		{"001.jpg", "002.jpg", true},
		{"010.jpg", "9.jpg", false},
		{"a.jpg", "b.jpg", true},
	}
	for _, c := range cases {
		if got := naturalLess(c.a, c.b); got != c.want {
			t.Errorf("naturalLess(%q,%q) = %v，期望 %v", c.a, c.b, got, c.want)
		}
	}
}
