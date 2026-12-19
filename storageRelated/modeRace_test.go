package storageRelated

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gzjjjfree/practice/core"
)

// TestModeIdentityConcurrency hammers mode-identity field access (Title,
// ModeIndices, ModeRecords, PracticeRecords swap) from a UI-like switching
// goroutine while the background save/load path runs concurrently.
// Designed to be run under `go test -race`; it fails loudly if any of those
// fields are touched without the agreed locks (ModeMu outermost, then
// PracticeRecordsMu).
func TestModeIdentityConcurrency(t *testing.T) {
	tmp := t.TempDir()
	SetStorageDir(tmp)

	state := core.NewAppState()
	state.CurrentFileName = "racebank"

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// UI-like mode switching: mirrors the showTypeSelection critical section.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			title := fmt.Sprintf("模式-%d", i%3)
			state.ModeMu.Lock()
			if state.Title != "" {
				state.ModeIndices[state.Title] = state.Index
			}
			state.Title = title
			state.Index = i % 7
			if state.ModeRecords == nil {
				state.ModeRecords = make(map[string]map[string]string)
			}
			if state.ModeRecords[title] == nil {
				state.ModeRecords[title] = make(map[string]string)
			}
			state.PracticeRecordsMu.Lock()
			state.PracticeRecords = state.ModeRecords[title]
			state.PracticeRecordsMu.Unlock()
			state.ModeMu.Unlock()
		}
	}()

	// Background path: debounced save + wholesale load/replacement.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			SavePracticeProgress(state)
			LoadPracticeRecordsFromLocal(state)
		}
	}()

	time.Sleep(300 * time.Millisecond)
	close(stop)
	wg.Wait()
}
