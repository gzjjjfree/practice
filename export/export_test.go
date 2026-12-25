package export

import "testing"

// TestOptionColumnIndex 锁定选项列定位回归：列偏移必须在 core.OptionLabels
// （A–L 权威集合）中按索引解析，小写标签归一化后命中，集合外/多字符标签
// 一律返回 -1（调用方跳过，不得写入错误列）。
func TestOptionColumnIndex(t *testing.T) {
	cases := []struct {
		label string
		want  int
	}{
		{"A", 0},
		{"D", 3},
		{"L", 11},
		{"a", 0},   // 小写归一化后命中，不再静默丢弃
		{"l", 11},  // 小写归一化后命中，不再静默丢弃
		{"M", -1},  // 集合外标签拒绝
		{"AB", -1}, // 多字符标签拒绝（旧字符运算会误算为 A 列）
		{"1", -1},
		{"", -1},
	}
	for _, c := range cases {
		if got := optionColumnIndex(c.label); got != c.want {
			t.Errorf("optionColumnIndex(%q) = %d, want %d", c.label, got, c.want)
		}
	}
}
