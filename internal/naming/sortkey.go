package naming

import (
	"strings"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

// sortKeyDigitWidth 是自然序里数字的补齐位数：短数字左补零，
// 这样 "2 卷" 会排在 "10 卷" 前面，而不是按字符串逐位比较。
const sortKeyDigitWidth = 12

// 排序分组前缀：英文/数字开头 → 1，汉字开头 → 2，其他符号开头 → 3。
// 常见的「字母 → 汉字」顺序就靠这个前缀实现。
const (
	sortClassASCII = '1'
	sortClassHan   = '2'
	sortClassOther = '3'
)

// SortKey 生成「按拼音排序」用的比较键。
//
// 规则：
//   - 标题先做 Normalize（全角转半角、小写、空白压缩）；
//   - 汉字转成不带声调的拼音音节，音节之间留空格；
//   - 连续数字按自然序补齐，避免 "10" 排在 "2" 前面；
//   - 首字符是字母/数字的排在汉字前面，其余符号开头的排最后。
//
// 键只用于 ORDER BY，不参与归并（归并仍用 sort_title）。
func SortKey(title string) string {
	s := Normalize(title)
	var b strings.Builder
	b.Grow(len(s) * 4)
	b.WriteByte(sortClass(s))

	digits := make([]rune, 0, 8)
	flushDigits := func() {
		if len(digits) == 0 {
			return
		}
		n := string(digits)
		if len(digits) < sortKeyDigitWidth {
			b.WriteString(strings.Repeat("0", sortKeyDigitWidth-len(digits)))
		}
		b.WriteString(n)
		digits = digits[:0]
	}

	args := pinyin.NewArgs()
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
			continue
		}
		flushDigits()
		if unicode.Is(unicode.Han, r) {
			if syl := pinyin.SinglePinyin(r, args); len(syl) > 0 {
				b.WriteString(syl[0])
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteRune(r)
	}
	flushDigits()
	return b.String()
}

// sorterClass 只看第一个有意义的字符，决定排序分组。
func sortClass(s string) byte {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return sortClassASCII
		case unicode.Is(unicode.Han, r):
			return sortClassHan
		case unicode.IsSpace(r), unicode.IsPunct(r):
			continue
		default:
			return sortClassOther
		}
	}
	return sortClassOther
}
