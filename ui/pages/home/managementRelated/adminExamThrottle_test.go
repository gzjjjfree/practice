package managementRelated

import (
	"sync/atomic"
	"testing"
	"time"
)

// TestThrottleFuncWithTrailingCancel 锁定回归：cancel 后挂起的尾调用不得执行。
// 题目选择页重建/向导关闭时，陈旧定时器不得再刷新已脱离窗口的控件；
// 旧实现尾调用直接在定时器 goroutine 执行 fn，且无任何取消手段。
func TestThrottleFuncWithTrailingCancel(t *testing.T) {
	var calls int32
	trigger, cancel := throttleFuncWithTrailing(func() {
		atomic.AddInt32(&calls, 1)
	}, 80*time.Millisecond)

	trigger() // 前沿：立即执行一次
	trigger() // 窗口期内再次触发：调度尾调用定时器
	cancel()  // 页面失效：取消挂起的尾调用

	time.Sleep(200 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("cancel 后尾调用不应执行，got %d 次（want 1）", got)
	}
}

// TestThrottleFuncWithTrailingFires 锁定：未取消时，窗口期内多次触发合并为
// 一次尾调用并在窗口结束后执行（最后一次勾选变更一定触发刷新）。
func TestThrottleFuncWithTrailingFires(t *testing.T) {
	var calls int32
	trigger, cancel := throttleFuncWithTrailing(func() {
		atomic.AddInt32(&calls, 1)
	}, 50*time.Millisecond)
	defer cancel()

	trigger() // 前沿：立即执行
	trigger() // 窗口期内触发：调度尾调用
	trigger() // 窗口期内重复触发：仅重排定时器

	time.Sleep(300 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Errorf("前沿 + 尾调用应共执行 2 次，got %d", got)
	}
}

// TestThrottleFuncWithTrailingCancelThenRetrigger 锁定：cancel 之后再次触发
// 仍可用（cancelled 标志被重置），尾调用不会被陈旧标志吞掉。
func TestThrottleFuncWithTrailingCancelThenRetrigger(t *testing.T) {
	var calls int32
	trigger, cancel := throttleFuncWithTrailing(func() {
		atomic.AddInt32(&calls, 1)
	}, 50*time.Millisecond)
	defer cancel()

	trigger() // 前沿执行
	cancel()  // 取消（此时无挂起定时器，仅置标志）
	trigger() // 前沿窗口内：应重新调度尾调用而非被 cancelled 标志吞掉

	time.Sleep(200 * time.Millisecond)
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Errorf("cancel 后重新触发应产生前沿+尾调用共 2 次，got %d", got)
	}
}
