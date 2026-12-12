package comicinfo

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const sampleXML = `<?xml version="1.0" encoding="utf-8"?>
<ComicInfo xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
  <Series> 海边的卡夫卡 </Series>
  <Title>第一话</Title>
  <Number>7</Number>
  <Volume>3</Volume>
  <Writer>某作者</Writer>
  <PageCount>99</PageCount>
</ComicInfo>`

func TestParse(t *testing.T) {
	info, err := Parse([]byte(sampleXML))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if info.Series != "海边的卡夫卡" {
		t.Fatalf("Series = %q，期望去掉首尾空格", info.Series)
	}
	if info.Title != "第一话" || info.Number != "7" || info.Volume != "3" || info.Writer != "某作者" {
		t.Fatalf("字段解析异常: %+v", info)
	}
	if info.Empty() {
		t.Fatal("有字段时不该判为空")
	}
}

func TestParseInvalid(t *testing.T) {
	if _, err := Parse([]byte("<NotComicInfo><Series>x</Series></NotComicInfo>")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("根节点不对时应返回 ErrInvalid，实际 %v", err)
	}
	if _, err := Parse([]byte("not xml at all")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("非 XML 时应返回 ErrInvalid，实际 %v", err)
	}
	if _, err := Parse(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("空内容时应返回 ErrInvalid，实际 %v", err)
	}
}

func TestLoadFromZip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.cbz")
	writeZip(t, path, map[string]string{
		"001.jpg":       "fake-image",
		"ComicInfo.xml": sampleXML,
	})

	info, err := Load(path, "cbz")
	if err != nil {
		t.Fatalf("读取压缩包元数据失败: %v", err)
	}
	if info.Series != "海边的卡夫卡" || info.Volume != "3" {
		t.Fatalf("压缩包元数据异常: %+v", info)
	}
}

func TestLoadFromImagesDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ComicInfo.xml"), []byte(sampleXML), 0o644); err != nil {
		t.Fatalf("写入元数据失败: %v", err)
	}
	info, err := Load(dir, "images")
	if err != nil {
		t.Fatalf("读取目录元数据失败: %v", err)
	}
	if info.Writer != "某作者" {
		t.Fatalf("Writer = %q", info.Writer)
	}
}

func TestLoadMissing(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "plain.cbz")
	writeZip(t, zipPath, map[string]string{"001.jpg": "fake-image"})

	if _, err := Load(zipPath, "cbz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("压缩包没有元数据时应返回 ErrNotFound，实际 %v", err)
	}
	imgDir := filepath.Join(dir, "ch01")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if _, err := Load(imgDir, "images"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("目录没有元数据时应返回 ErrNotFound，实际 %v", err)
	}
	// 旧格式（cbr/epub）暂不解析，也不该报错。
	if _, err := Load(filepath.Join(dir, "x.cbr"), "cbr"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未支持的格式应返回 ErrNotFound，实际 %v", err)
	}
}

func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建压缩包失败: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("创建条目失败: %v", err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("写入条目失败: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭压缩包失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭文件失败: %v", err)
	}
}

func TestParseGBK(t *testing.T) {
	// 不带编码声明、内容为 GBK 的中文元数据。
	plain := `<ComicInfo><Series>海贼王</Series><Writer>尾田荣一郎</Writer></ComicInfo>`
	gbk, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(plain))
	if err != nil {
		t.Fatalf("构造 GBK 数据失败: %v", err)
	}
	info, err := Parse(gbk)
	if err != nil {
		t.Fatalf("GBK 内容解析失败: %v", err)
	}
	if info.Series != "海贼王" || info.Writer != "尾田荣一郎" {
		t.Fatalf("GBK 解码异常: %+v", info)
	}

	// 声明 encoding="gb2312" 的旧文件。
	declared := `<?xml version="1.0" encoding="gb2312"?><ComicInfo><Series>火影忍者</Series></ComicInfo>`
	gbk2, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(declared))
	if err != nil {
		t.Fatalf("构造 GBK 数据失败: %v", err)
	}
	info, err = Parse(gbk2)
	if err != nil {
		t.Fatalf("声明 GB2312 的内容解析失败: %v", err)
	}
	if info.Series != "火影忍者" {
		t.Fatalf("Series = %q", info.Series)
	}
}
