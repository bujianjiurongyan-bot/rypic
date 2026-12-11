package naming

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		in     string
		title  string
		author string
		vol    string
		num    float64
		tags   []string
	}{
		{
			in:     "(同人志) [作者A] 某作品 #01 (出处).pdf",
			title:  "某作品",
			author: "作者A",
			vol:    "01",
			num:    1,
			tags:   []string{"同人志", "出处"},
		},
		{
			in:    "某作品 第02話.cbz",
			title: "某作品",
			vol:   "02",
			num:   2,
		},
		{
			in:    "某作品 Vol.3.zip",
			title: "某作品",
			vol:   "3",
			num:   3,
		},
		{
			in:    "某作品 v04.pdf",
			title: "某作品",
			vol:   "04",
			num:   4,
		},
		{
			in:    "某作品 25.5.pdf",
			title: "某作品 25.5",
			vol:   "",
			num:   0,
		},
		{
			in:    "某作品 #25.5.pdf",
			title: "某作品",
			vol:   "25.5",
			num:   25.5,
		},
		{
			in:    "某作品 上.pdf",
			title: "某作品",
			vol:   "上",
			num:   0,
		},
		{
			in:     "[作者B] 单卷作品.pdf",
			title:  "单卷作品",
			author: "作者B",
			vol:    "",
			num:    0,
			tags:   nil,
		},
	}

	for _, c := range cases {
		got := Parse(c.in)
		if got.Title != c.title {
			t.Errorf("%q 标题 = %q，期望 %q", c.in, got.Title, c.title)
		}
		if got.Author != c.author {
			t.Errorf("%q 作者 = %q，期望 %q", c.in, got.Author, c.author)
		}
		if got.Volume != c.vol {
			t.Errorf("%q 序号 = %q，期望 %q", c.in, got.Volume, c.vol)
		}
		if got.VolumeNum != c.num {
			t.Errorf("%q 序号数值 = %v，期望 %v", c.in, got.VolumeNum, c.num)
		}
		if len(got.Tags) != len(c.tags) {
			t.Fatalf("%q 标签 = %v，期望 %v", c.in, got.Tags, c.tags)
		}
		for i := range got.Tags {
			if got.Tags[i] != c.tags[i] {
				t.Errorf("%q 第 %d 个标签 = %q，期望 %q", c.in, i, got.Tags[i], c.tags[i])
			}
		}
	}
}

func TestParseFallbackTitle(t *testing.T) {
	got := Parse("(DL版)[作者]")
	if got.Title == "" {
		t.Fatal("全为标签时不应得到空标题")
	}
	if got.Author != "作者" {
		t.Fatalf("作者 = %q", got.Author)
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ＡＢＣ　ＤＥＦ", "abc def"},
		{"作品　第一巻", "作品 第一巻"},
		{"  spaced   text  ", "spaced text"},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}
