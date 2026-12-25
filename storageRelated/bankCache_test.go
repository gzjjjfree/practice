package storageRelated

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gzjjjfree/practice/parser"
)

// TestLoadBankDataCachedReusesParsedBank 锁定搜索页性能回归：
// 文件未变化（mtime/size 相同）时，重复调用必须返回同一个 *parser.BankData
// 指针（缓存命中，跳过磁盘读取与 JSON 解析）；文件被修改后缓存必须失效
// 并返回新内容。搜索页每次搜索（按钮/题型筛选/防抖/首次渲染）都会走该缓存，
// 修复前每次搜索都对所有题库重复 ReadFileWithChecksum + json.Unmarshal。
func TestLoadBankDataCachedReusesParsedBank(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "txtData_bank_1.json")

	want := parser.BankData{
		DisplayName: "缓存题库",
		StorageKey:  "txtData_bank_1",
		Questions: []parser.QuestionItem{
			{ID: "1", Type: "单选题", Content: "1+1=?", Answer: "A", Options: parser.OptionMap{"A": "2", "B": "3"}},
		},
	}
	jsonData, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteFileWithChecksum(path, jsonData); err != nil {
		t.Fatal(err)
	}

	first, err := LoadBankDataCached(path)
	if err != nil {
		t.Fatal(err)
	}
	if first.DisplayName != want.DisplayName || len(first.Questions) != 1 {
		t.Fatalf("first load mismatch: %+v", first)
	}

	// 文件未变：必须命中缓存（返回同一指针，未重新读取/解析）。
	second, err := LoadBankDataCached(path)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("expected cache hit to return the same *parser.BankData pointer")
	}

	// 同尺寸不同内容 + mtime 前移：缓存必须失效并返回新数据。
	updated := parser.BankData{
		DisplayName: "缓存题库",
		StorageKey:  "txtData_bank_1",
		Questions: []parser.QuestionItem{
			{ID: "1", Type: "单选题", Content: "2+2=?", Answer: "B", Options: parser.OptionMap{"A": "3", "B": "4"}},
		},
	}
	updatedJSON, err := json.Marshal(updated)
	if err != nil {
		t.Fatal(err)
	}
	if len(updatedJSON) != len(jsonData) {
		t.Fatalf("test setup: payload size changed (%d -> %d), cannot isolate mtime invalidation", len(jsonData), len(updatedJSON))
	}
	if err := AtomicWriteFileWithChecksum(path, updatedJSON); err != nil {
		t.Fatal(err)
	}
	newTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	third, err := LoadBankDataCached(path)
	if err != nil {
		t.Fatal(err)
	}
	if third == first {
		t.Fatal("expected cache invalidation after mtime change")
	}
	if len(third.Questions) != 1 || third.Questions[0].Content != "2+2=?" {
		t.Fatalf("stale cache served after file change: %+v", third.Questions)
	}
}

// TestLoadBankDataCachedMissingFileNotCached 确保读取失败（文件不存在）时
// 返回错误且不写入缓存；文件随后创建后能正常加载。
func TestLoadBankDataCachedMissingFileNotCached(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "txtData_missing_1.json")

	if _, err := LoadBankDataCached(path); err == nil {
		t.Fatal("expected error for missing file")
	}

	bank := parser.BankData{DisplayName: "后建题库", StorageKey: "txtData_missing_1"}
	jsonData, err := json.Marshal(bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteFileWithChecksum(path, jsonData); err != nil {
		t.Fatal(err)
	}
	got, err := LoadBankDataCached(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "后建题库" {
		t.Fatalf("DisplayName mismatch: got %q", got.DisplayName)
	}
}

// TestLoadBankDataCachedConcurrent 在 -race 下验证缓存的并发安全：搜索页从
// 后台 goroutine 调用 LoadBankDataCached，同时可能有题库保存路径重写文件
// （AtomicWriteFileWithChecksum 为 temp+rename 原子写）。
func TestLoadBankDataCachedConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "txtData_race_1.json")

	bank := parser.BankData{
		DisplayName: "并发题库",
		StorageKey:  "txtData_race_1",
		Questions: []parser.QuestionItem{
			{ID: "1", Type: "单选题", Content: "并发?", Answer: "A", Options: parser.OptionMap{"A": "是", "B": "否"}},
		},
	}
	jsonData, err := json.Marshal(bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := AtomicWriteFileWithChecksum(path, jsonData); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// 读方：模拟搜索页后台协程反复加载。
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				got, err := LoadBankDataCached(path)
				if err != nil {
					t.Error(err)
					return
				}
				if got.DisplayName != "并发题库" || len(got.Questions) != 1 {
					t.Errorf("unexpected bank data: %+v", got)
					return
				}
			}
		}()
	}

	// 写方：模拟题库保存路径并发重写同一文件。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := AtomicWriteFileWithChecksum(path, jsonData); err != nil {
				t.Error(err)
				return
			}
		}
	}()

	time.Sleep(200 * time.Millisecond)
	close(stop)
	wg.Wait()
}
