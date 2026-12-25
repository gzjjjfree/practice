package practiceRelated

import (
	"regexp"
	"testing"
)

// uuidV4Regexp 匹配 RFC 4122 v4 UUID 的标准文本形态（8-4-4-4-12 十六进制，
// 版本位固定为 4，变体位为 8/9/a/b）。
var uuidV4Regexp = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestGenerateNewQuestionIDIsStableUUID 锁定回归：新增题目 ID 必须是随机
// UUID v4，而不是旧实现的 max+1 位置性编号。位置性编号在删除题目后会复用
// 已删题目的 ID，错题集/答题记录（以 ID 为 key）会因此映射到错误的题目。
func TestGenerateNewQuestionIDIsStableUUID(t *testing.T) {
	const samples = 1000
	seen := make(map[string]bool, samples)
	for i := 0; i < samples; i++ {
		id := generateNewQuestionID()
		if !uuidV4Regexp.MatchString(id) {
			t.Fatalf("generateNewQuestionID() = %q, want RFC 4122 v4 UUID", id)
		}
		if seen[id] {
			t.Fatalf("generateNewQuestionID() produced duplicate ID %q at iteration %d", id, i)
		}
		seen[id] = true
	}
}

// TestIsNumericQuestionID 锁定编号展示回退判定：数字形态（历史位置性编号）
// 为 true，UUID/空串为 false。
func TestIsNumericQuestionID(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"1", true},
		{"51", true},
		{"0", true},
		{"", false},
		{"550e8400-e29b-41d4-a716-446655440000", false},
		{"abc", false},
		{"-1", false},
	}
	for _, tc := range cases {
		if got := isNumericQuestionID(tc.id); got != tc.want {
			t.Errorf("isNumericQuestionID(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}
