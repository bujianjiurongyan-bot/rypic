// Package archive 读取打包成压缩包的漫画（CBZ/ZIP）。
//
// 需求 FR-53：按中央目录随机读页，不整包解压；
// 需求 FR-54：非 UTF-8 文件名按 GB18030 回退解码。
package archive

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// ErrEntryNotFound 表示压缩包内没有该条目。
var ErrEntryNotFound = errors.New("archive: 条目不存在")

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true,
}

// Entry 是压缩包内的一张图。
type Entry struct {
	Name string
}

// List 返回压缩包内的图片条目，按自然序排列（001.jpg < 002.jpg < 010.jpg）。
func List(path string) ([]Entry, error) {
	names, err := listNames(path)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(names))
	for _, n := range names {
		out = append(out, Entry{Name: n})
	}
	return out, nil
}

// Count 返回压缩包内的图片数量。
func Count(path string) (int, error) {
	names, err := listNames(path)
	if err != nil {
		return 0, err
	}
	return len(names), nil
}

// Read 读取指定条目的内容。
func Read(path, name string) ([]byte, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("archive: 打开压缩包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()

	for _, f := range zr.File {
		if decodeName(f) != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("archive: 打开条目失败: %w", err)
		}
		defer func() { _ = rc.Close() }()
		data, err := io.ReadAll(io.LimitReader(rc, maxEntryBytes))
		if err != nil {
			return nil, fmt.Errorf("archive: 读取条目失败: %w", err)
		}
		return data, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrEntryNotFound, name)
}

// maxEntryBytes 限制单个条目的读取上限，防止压缩炸弹。
const maxEntryBytes = 64 << 20

// ReadNamed 读取压缩包内文件名（不含目录、大小写不敏感）匹配的条目。
// 用于 ComicInfo.xml 这类元数据文件——它们不在图片列表里，List 看不到。
func ReadNamed(path, base string) ([]byte, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("archive: 打开压缩包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := decodeName(f)
		if !strings.EqualFold(filepath.Base(name), base) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("archive: 打开条目失败: %w", err)
		}
		defer func() { _ = rc.Close() }()
		data, err := io.ReadAll(io.LimitReader(rc, maxEntryBytes))
		if err != nil {
			return nil, fmt.Errorf("archive: 读取条目失败: %w", err)
		}
		return data, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrEntryNotFound, base)
}

func listNames(path string) ([]string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("archive: 打开压缩包失败: %w", err)
	}
	defer func() { _ = zr.Close() }()

	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := decodeName(f)
		base := filepath.Base(name)
		// 跳过 macOS 资源分叉与隐藏文件。
		if strings.HasPrefix(base, ".") || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if !imageExts[strings.ToLower(filepath.Ext(base))] {
			continue
		}
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return naturalLess(filepath.Base(names[i]), filepath.Base(names[j]))
	})
	return names, nil
}

// decodeName 处理非 UTF-8 文件名（中文压缩包常见 GBK/GB18030）。
func decodeName(f *zip.File) string {
	name := f.Name
	if utf8.ValidString(name) {
		return name
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().String(name)
	if err != nil || decoded == "" {
		return name
	}
	return decoded
}

// naturalLess 按数字段比较，避免 10.jpg 排在 2.jpg 前面。
func naturalLess(a, b string) bool {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if isDigit(ra[i]) && isDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && isDigit(ra[i]) {
				i++
			}
			for j < len(rb) && isDigit(rb[j]) {
				j++
			}
			na := strings.TrimLeft(string(ra[si:i]), "0")
			nb := strings.TrimLeft(string(rb[sj:j]), "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		if ra[i] != rb[j] {
			return ra[i] < rb[j]
		}
		i++
		j++
	}
	return len(ra)-i < len(rb)-j
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }
