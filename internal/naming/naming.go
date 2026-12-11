// Package naming 解析漫画文件名与目录名（需求文档第 6 节）。
//
// 规则概览：形如「(标签) [作者] 标题 #序号 (出处).扩展名」，
// 前置圆括号剥离为标签，方括号剥离为作者，其余为主体标题，序号用于排序。
package naming

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Info 是一次命名解析的结果。
type Info struct {
	// Title 是剥离标签、作者、序号后的主体标题。
	Title string
	// Author 是方括号中的作者或社团。
	Author string
	// Tags 是前置圆括号与尾部圆括号中的标签（含出处）。
	Tags []string
	// Volume 是原始序号文本，例如 "01"、"上"、"25.5"。
	Volume string
	// VolumeNum 是数值化序号，无法解析时为 0；小数（如 25.5）受支持。
	VolumeNum float64
}

var (
	reBracket  = regexp.MustCompile(`\[([^\]]*)\]`)
	reLeading  = regexp.MustCompile(`^\s*\(([^)]*)\)`)
	reTrailing = regexp.MustCompile(`\(([^)]*)\)\s*$`)

	volumePatterns = []*regexp.Regexp{
		regexp.MustCompile(`#\s*(\d+(?:\.\d+)?)`),
		regexp.MustCompile(`第\s*(\d+(?:\.\d+)?)\s*[話话巻卷回集册]`),
		regexp.MustCompile(`(?i)\bvol\.?\s*(\d+(?:\.\d+)?)`),
		regexp.MustCompile(`(?i)\bv\s*(\d+(?:\.\d+)?)`),
	}
	// 仅匹配独立成词的卷次标记，避免把「中国」「上手」这类词切开。
	reVolumeText = regexp.MustCompile(`(?:^|\s)(前編|後編|前篇|后篇|上巻|下巻|上|中|下)(?:\s|$)`)
	reVolumeWord = regexp.MustCompile(`^(前編|後編|前篇|后篇|上巻|下巻|上|中|下)$`)
)

// Parse 解析文件名或目录名（可带扩展名）。
func Parse(name string) Info {
	s := strings.TrimSpace(filepath.Base(name))
	s = strings.TrimSuffix(s, filepath.Ext(s))

	var info Info

	// 作者：取第一个方括号内容，其余方括号视为标签。
	for i, m := range reBracket.FindAllStringSubmatch(s, -1) {
		value := strings.TrimSpace(m[1])
		if value == "" {
			continue
		}
		if i == 0 && info.Author == "" {
			info.Author = value
		} else {
			info.Tags = append(info.Tags, value)
		}
		s = strings.Replace(s, m[0], " ", 1)
	}

	// 前置圆括号：标签。尾部圆括号：出处标签。
	for {
		m := reLeading.FindStringSubmatch(s)
		if m == nil {
			break
		}
		if v := strings.TrimSpace(m[1]); v != "" {
			info.Tags = append(info.Tags, v)
		}
		s = strings.TrimSpace(strings.Replace(s, m[0], "", 1))
	}
	for {
		m := reTrailing.FindStringSubmatch(s)
		if m == nil {
			break
		}
		if v := strings.TrimSpace(m[1]); v != "" {
			info.Tags = append(info.Tags, v)
		}
		s = strings.TrimSpace(strings.Replace(s, m[0], "", 1))
	}

	// 序号：#1 / 第01話 / Vol.1 / v01。
	for _, re := range volumePatterns {
		if m := re.FindStringSubmatch(s); m != nil {
			info.Volume = m[1]
			info.VolumeNum, _ = strconv.ParseFloat(m[1], 64)
			s = strings.Replace(s, m[0], " ", 1)
			break
		}
	}
	// 序号：上/下/前編/後編 这类文字。
	if info.Volume == "" {
		if m := reVolumeText.FindStringSubmatch(s); m != nil {
			info.Volume = m[1]
			s = strings.Replace(s, m[0], " ", 1)
		}
	}

	info.Title = NormalizeSpace(s)
	if info.Title == "" {
		// 全是标签时退回原始名，避免出现空标题。
		info.Title = NormalizeSpace(filepath.Base(name))
	}
	return info
}

// NormalizeSpace 压缩连续空白并去掉首尾空白。
func NormalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// Normalize 生成用于排序与匹配的归一化标题（需求 6.2）：
// 全角转半角、小写、空白压缩。
func Normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\u3000': // 全角空格
			b.WriteRune(' ')
		case r >= '\uFF01' && r <= '\uFF5E': // 全角 ASCII
			b.WriteRune(r - 0xFEE0)
		default:
			b.WriteRune(r)
		}
	}
	return strings.ToLower(NormalizeSpace(b.String()))
}
