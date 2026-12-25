package managementRelated

import (
	"testing"

	"github.com/gzjjjfree/practice/core"
)

// TestClampPaginationPageTotalZero 锁定回归：总数归零时页码必须收敛回第 1 页（0）。
// 场景：从非首页删除最后一条数据后 total=0，若页码不收敛，分页栏会显示
// "共 0 条 · 第 X/1 页"（X > Y 的错误页数），且 currentUserPage/currentAdminPage
// 停留在越界页码，后续翻页继续从错误页码出发。
func TestClampPaginationPageTotalZero(t *testing.T) {
	// 每页 20 条：原第 2 页（页码 1）删除最后一条后 total=0，页码应收敛为 0。
	if got := clampPaginationPage(1, 0, core.PaginationPageSize); got != 0 {
		t.Errorf("total=0 时页码应收敛为 0，got %d", got)
	}
	// 更深的越界页码同样收敛为 0。
	if got := clampPaginationPage(7, 0, core.PaginationPageSize); got != 0 {
		t.Errorf("total=0 时页码应收敛为 0，got %d", got)
	}
	// 首页请求 total=0 保持不变。
	if got := clampPaginationPage(0, 0, core.PaginationPageSize); got != 0 {
		t.Errorf("total=0 且 page=0 时应保持 0，got %d", got)
	}
}

// TestClampPaginationPageOutOfRange 页码超出最后一页时收敛到最后一个有效页；
// 有效页码与首页保持不变；负数页码收敛为 0。
func TestClampPaginationPageOutOfRange(t *testing.T) {
	// total=21、pageSize=20 → 共 2 页（页码 0、1）。
	if got := clampPaginationPage(3, 21, core.PaginationPageSize); got != 1 {
		t.Errorf("expected clamp to maxPage 1, got %d", got)
	}
	// 恰好为最后一页：不变。
	if got := clampPaginationPage(1, 21, core.PaginationPageSize); got != 1 {
		t.Errorf("expected page 1 unchanged, got %d", got)
	}
	// 首页：不变。
	if got := clampPaginationPage(0, 21, core.PaginationPageSize); got != 0 {
		t.Errorf("expected page 0 unchanged, got %d", got)
	}
	// 负数页码：收敛为 0。
	if got := clampPaginationPage(-2, 21, core.PaginationPageSize); got != 0 {
		t.Errorf("expected negative page clamped to 0, got %d", got)
	}
	// 整除边界：total=40、pageSize=20 → 共 2 页，页码 1 有效，页码 2 越界。
	if got := clampPaginationPage(2, 40, core.PaginationPageSize); got != 1 {
		t.Errorf("expected clamp to maxPage 1, got %d", got)
	}
}