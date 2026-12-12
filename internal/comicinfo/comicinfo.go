// Package comicinfo 解析 ComicRack 的 ComicInfo.xml（需求 FR-61）。
//
// 支持三种来源：
//   - CBZ/ZIP 内任意目录下的 ComicInfo.xml（每卷独立）
//   - 散图目录内的 ComicInfo.xml（每个卷目录一份）
//   - 与 PDF 同目录的 ComicInfo.xml（同目录多卷共享，只取系列与作者）
//
// 只读取文本字段，页数仍以实际文件为准，避免被元数据写错。
package comicinfo

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"gitee.com/bujianjiurongyan/rypic/internal/archive"
)

// MaxBytes 是 ComicInfo.xml 的读取上限；正常文件只有几 KB。
const MaxBytes = 1 << 20

var (
	// ErrNotFound 表示没有 ComicInfo.xml，属于正常情况。
	ErrNotFound = errors.New("comicinfo: 未找到 ComicInfo.xml")
	// ErrInvalid 表示文件存在但不是合法的 ComicInfo。
	ErrInvalid = errors.New("comicinfo: ComicInfo.xml 内容无法解析")
)

// Info 是我们会用到的元数据字段。
type Info struct {
	Series string
	Title  string
	Number string
	Volume string
	Writer string
}

// Empty 表示没有任何可用字段。
func (i Info) Empty() bool {
	return i.Series == "" && i.Title == "" && i.Number == "" && i.Volume == "" && i.Writer == ""
}

type xmlInfo struct {
	XMLName xml.Name `xml:"ComicInfo"`
	Series  string   `xml:"Series"`
	Title   string   `xml:"Title"`
	Number  string   `xml:"Number"`
	Volume  string   `xml:"Volume"`
	Writer  string   `xml:"Writer"`
}

// Parse 解析 XML 字节。
func Parse(data []byte) (Info, error) {
	if len(data) == 0 {
		return Info{}, fmt.Errorf("%w: 文件为空", ErrInvalid)
	}
	info, err := parse(data)
	if err == nil {
		return info, nil
	}
	// 没有声明编码、内容又不是 UTF-8 时，按 GB18030 再试一次（中文圈常见）。
	if !utf8.Valid(data) {
		if decoded, derr := simplifiedchinese.GB18030.NewDecoder().Bytes(data); derr == nil {
			return parse(decoded)
		}
	}
	return Info{}, err
}

func parse(data []byte) (Info, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	// 声明了 GBK/GB2312 的旧文件，按 GB18030 解码（GBK 是它的子集）。
	dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(strings.TrimSpace(charset)) {
		case "gbk", "gb2312", "gb18030", "x-gbk":
			raw, err := io.ReadAll(input)
			if err != nil {
				return nil, err
			}
			out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
			if err != nil {
				return nil, err
			}
			return bytes.NewReader(out), nil
		}
		return input, nil
	}

	var raw xmlInfo
	if err := dec.Decode(&raw); err != nil {
		return Info{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return Info{
		Series: strings.TrimSpace(raw.Series),
		Title:  strings.TrimSpace(raw.Title),
		Number: strings.TrimSpace(raw.Number),
		Volume: strings.TrimSpace(raw.Volume),
		Writer: strings.TrimSpace(raw.Writer),
	}, nil
}

// Load 按卷类型读取元数据。format 取值与 book.format 一致。
func Load(path, format string) (Info, error) {
	switch format {
	case "cbz", "zip":
		data, err := archive.ReadNamed(path, "ComicInfo.xml")
		if err != nil {
			if errors.Is(err, archive.ErrEntryNotFound) {
				return Info{}, ErrNotFound
			}
			return Info{}, err
		}
		return Parse(data)
	case "images":
		return loadFile(filepath.Join(path, "ComicInfo.xml"))
	case "pdf":
		// 只认同目录的 ComicInfo.xml：同名 xml 常见于别的工具，容易误判。
		return loadFile(filepath.Join(filepath.Dir(path), "ComicInfo.xml"))
	default:
		return Info{}, ErrNotFound
	}
}

func loadFile(path string) (Info, error) {
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Info{}, ErrNotFound
		}
		return Info{}, err
	}
	if st.IsDir() || st.Size() > MaxBytes {
		return Info{}, ErrNotFound
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Info{}, err
	}
	return Parse(data)
}
