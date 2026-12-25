package core

import (
	"fmt"
	"sync"
	"testing"

	"github.com/gzjjjfree/practice/network"
)

// gatedBankAPIClient 让两个题库的下载同时处于进行中，验证每个下载的回调
// 都携带自己的数据，而不是依赖共享的当前题库字段（该字段会被其他下载覆盖）。
type gatedBankAPIClient struct {
	MockAPIClient

	mu      sync.Mutex
	started map[int]chan struct{}
	gates   map[int]chan struct{}
}

func newGatedBankAPIClient() *gatedBankAPIClient {
	return &gatedBankAPIClient{
		started: map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})},
		gates:   map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})},
	}
}

func (m *gatedBankAPIClient) DownloadServerBankForExam(bankID int) (*network.ServerBankData, error) {
	m.mu.Lock()
	start := m.started[bankID]
	gate := m.gates[bankID]
	m.mu.Unlock()

	close(start)
	<-gate
	return &network.ServerBankData{
		BankID: bankID,
		Questions: []network.ServerQuestion{
			{ID: fmt.Sprintf("q-%d", bankID), Content: fmt.Sprintf("question from bank %d", bankID)},
		},
	}, nil
}

// TestDownloadServerBankForExam_DeliversOwnDataPerDownload 回归共享状态耦合：
// 并发下载题库 1 与 2 时，回调必须分别收到对应题库的数据；不能读取/返回
// 共享的当前题库字段（后者会被后完成的下载覆盖，导致错题数据混入）。
func TestDownloadServerBankForExam_DeliversOwnDataPerDownload(t *testing.T) {
	api := newGatedBankAPIClient()
	state := NewAppStateWithDeps(api, &MockTokenStorage{})

	type downloadResult struct {
		bankID  int
		data    *network.ServerBankData
		success bool
		msg     string
	}
	results := make(chan downloadResult, 2)
	var wg sync.WaitGroup
	for _, bankID := range []int{1, 2} {
		wg.Add(1)
		go func(bankID int) {
			defer wg.Done()
			state.DownloadServerBankForExam(bankID, func(success bool, msg string, data *network.ServerBankData) {
				results <- downloadResult{bankID: bankID, data: data, success: success, msg: msg}
			})
		}(bankID)
	}

	<-api.started[1]
	<-api.started[2]

	// 先释放 bank 2，再释放 bank 1：即使回调共享/覆盖某个最新数据源，
	// 晚到的 bank 1 回调也必须拿到 bank 1 的数据而不是 bank 2。
	close(api.gates[2])
	if got := <-results; got.bankID != 2 || !got.success || got.data == nil || got.data.BankID != 2 {
		t.Errorf("bank 2 回调数据不正确: %+v", got)
	}
	close(api.gates[1])
	if got := <-results; got.bankID != 1 || !got.success || got.data == nil || got.data.BankID != 1 {
		t.Errorf("bank 1 回调数据不正确: %+v", got)
	}
	wg.Wait()
}
