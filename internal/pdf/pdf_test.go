package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// makePDF 生成一个只有空白页的最小合法 PDF，用于离线测试。
func makePDF(pages int) []byte {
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
	content := "q Q"
	for i := 1; i <= pages; i++ {
		writeObj(2+pages+i, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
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

func writeTemp(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.pdf")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写入测试 PDF 失败: %v", err)
	}
	return path
}

func TestInspectPages(t *testing.T) {
	for _, pages := range []int{1, 3, 7} {
		path := writeTemp(t, makePDF(pages))
		info, err := Inspect(context.Background(), path)
		if err != nil {
			t.Fatalf("%d 页 PDF 探测失败: %v", pages, err)
		}
		if info.Pages != pages {
			t.Fatalf("页数 = %d，期望 %d", info.Pages, pages)
		}
		// 空白页没有图像，应判定为矢量（回退渲染）。
		if info.Mode != ModeVector {
			t.Fatalf("模式 = %q，期望 %q", info.Mode, ModeVector)
		}
	}
}

func TestInspectInvalid(t *testing.T) {
	path := writeTemp(t, []byte("this is not a pdf"))
	if _, err := Inspect(context.Background(), path); !errors.Is(err, ErrInvalid) {
		t.Fatalf("非法文件应返回 ErrInvalid，实际 %v", err)
	}
}

func TestInspectMissingFile(t *testing.T) {
	_, err := Inspect(context.Background(), filepath.Join(t.TempDir(), "nope.pdf"))
	if err == nil {
		t.Fatal("不存在的文件应报错")
	}
}
