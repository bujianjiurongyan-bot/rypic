package naming

import (
	"sort"
	"testing"
)

func TestSortKeyPinyinOrder(t *testing.T) {
	titles := []string{"张三", "李四", "王五", "阿呆", "白展堂", "长条漫", "普通漫画"}
	keys := make(map[string]string, len(titles))
	for _, title := range titles {
		keys[title] = SortKey(title)
	}
	sorted := append([]string(nil), titles...)
	sort.Slice(sorted, func(i, j int) bool { return keys[sorted[i]] < keys[sorted[j]] })
	// 「长」在 go-pinyin 里默认读 zhang，所以排到「张」之后。
	want := []string{"阿呆", "白展堂", "李四", "普通漫画", "王五", "张三", "长条漫"}
	for i := range want {
		if sorted[i] != want[i] {
			t.Fatalf("拼音顺序 = %v，期望 %v（键：%v）", sorted, want, keys)
		}
	}
}

func TestSortKeyClassAndNatural(t *testing.T) {
	// 数字自然序：2 卷在 10 卷之前。
	if SortKey("2 卷") >= SortKey("10 卷") {
		t.Fatalf("数字未按自然序：%q >= %q", SortKey("2 卷"), SortKey("10 卷"))
	}
	// 字母开头排在汉字前面。
	if SortKey("B 组") >= SortKey("阿呆") {
		t.Fatalf("字母未排在汉字前：%q >= %q", SortKey("B 组"), SortKey("阿呆"))
	}
	// 同样的标题（含全角/大小写差异）得到同样的键。
	if SortKey("Ｃ 作品") != SortKey("c 作品") {
		t.Fatalf("归一化后键不一致: %q vs %q", SortKey("Ｃ 作品"), SortKey("c 作品"))
	}
}
