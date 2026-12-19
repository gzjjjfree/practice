package storageRelated

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/parser"
)

// bankCacheEntry caches a parsed BankData together with the file identity it was
// read from, so repeated lookups (list rendering, bank switching) skip re-reading
// and re-unmarshalling unchanged files.
type bankCacheEntry struct {
	modTime     time.Time
	size        int64
	displayName string
	// data is shared READ-ONLY: callers must not mutate the returned *parser.BankData.
	data *parser.BankData
}

const maxBankCacheEntries = 32

var (
	bankCacheMu sync.Mutex
	bankCache   = make(map[string]bankCacheEntry)
)

// loadBankDataCached reads and parses the bank JSON at absPath, reusing a cached
// parse while the file's modTime and size are unchanged. Returns an error when the
// file is missing or unparseable; the cached entry is only stored on full success.
func loadBankDataCached(absPath string) (*parser.BankData, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, err
	}

	bankCacheMu.Lock()
	if e, ok := bankCache[absPath]; ok && e.modTime.Equal(info.ModTime()) && e.size == info.Size() {
		cached := e.data
		bankCacheMu.Unlock()
		return cached, nil
	}
	bankCacheMu.Unlock()

	bytesData, err := ReadFileWithChecksum(absPath)
	if err != nil {
		return nil, err
	}
	var bankData parser.BankData
	if err := json.Unmarshal(bytesData, &bankData); err != nil {
		return nil, err
	}

	bankCacheMu.Lock()
	// Trim oldest entries when the cache exceeds its bound (banks are few; this only
	// guards against unbounded growth across long sessions with many distinct banks).
	if len(bankCache) >= maxBankCacheEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, e := range bankCache {
			if oldestKey == "" || e.modTime.Before(oldestTime) {
				oldestKey, oldestTime = k, e.modTime
			}
		}
		delete(bankCache, oldestKey)
	}
	bankCache[absPath] = bankCacheEntry{modTime: info.ModTime(), size: info.Size(), displayName: bankData.DisplayName, data: &bankData}
	bankCacheMu.Unlock()

	return &bankData, nil
}

// RefreshLocalFilesList 扫描本地沙盒目录中的 .json 题库文件，更新已存储文件列表。
func RefreshLocalFilesList(state *core.AppState) {
	// 7.3.1 清理过期临时文件与 7.3.2 存储空间监控
	CleanupExpiredStorageFiles()
	CheckStorageSpace()

	storageDir := GetStorageDir()
	files, err := os.ReadDir(storageDir)
	if err != nil {
		slog.Warn("ReadDir failed", "dir", storageDir, "err", err)
		return
	}

	type FileInfo struct {
		Key       string
		Timestamp int64
	}

	var fileList []FileInfo

	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".json") {
			// 屏蔽掉错题集和收藏集，防止它们作为独立题库被展示
			if strings.Contains(f.Name(), "错题") || strings.Contains(f.Name(), "收藏") || strings.Contains(f.Name(), "答题记录") {
				continue
			}

			name := strings.TrimSuffix(f.Name(), ".json")

			// 只处理题库文件（以 xxxData_ 开头），排除 preferences.json 等非题库文件
			if !strings.HasPrefix(name, "xlsxData_") && !strings.HasPrefix(name, "xlsData_") &&
				!strings.HasPrefix(name, "txtData_") && !strings.HasPrefix(name, "txtsData_") &&
				!strings.HasPrefix(name, "jsonData_") {
				continue
			}
			// 假设 key 格式为: 类型Data_文件名_时间戳
			parts := strings.Split(name, "_")
			if len(parts) >= 3 {
				tsStr := parts[len(parts)-1]
				ts, err := strconv.ParseInt(tsStr, 10, 64)
				if err != nil {
					// 文件名末段不是数字（如题库名本身含下划线）时，回退到文件真实修改时间，
					// 避免 ts=0 导致排序错乱。
					if fi, ferr := f.Info(); ferr == nil {
						ts = fi.ModTime().UnixNano() / int64(time.Millisecond)
					} else {
						ts = time.Now().UnixNano() / int64(time.Millisecond)
					}
				}
				fileList = append(fileList, FileInfo{Key: name, Timestamp: ts})
			} else {
				fileList = append(fileList, FileInfo{Key: name, Timestamp: time.Now().UnixNano() / int64(time.Millisecond)})
			}
		}
	}

	sort.Slice(fileList, func(i, j int) bool {
		return fileList[i].Timestamp < fileList[j].Timestamp
	})

	var finalKeys []string
	for i := len(fileList) - 1; i >= 0; i-- {
		finalKeys = append(finalKeys, fileList[i].Key)
	}

	state.StoredFiles = finalKeys
}

// GetBankDisplayName 获取题库的显示名称（优先从缓存/本地 JSON 中读取 DisplayName，若不存在或失败则回退到 ExtractFileName）。
func GetBankDisplayName(storageKey string) string {
	storageDir := GetStorageDir()
	absoluteReadPath := filepath.Join(storageDir, storageKey+".json")
	if bankData, err := loadBankDataCached(absoluteReadPath); err == nil && bankData.DisplayName != "" {
		return bankData.DisplayName
	}
	return parser.ExtractFileName(storageKey)
}

// LoadAndRenderBank 从本地加载指定题库并刷新界面状态。
func LoadAndRenderBank(w fyne.Window, state *core.AppState, targetKey string) {
	state.CurrentStorageKey = targetKey
	state.CurrentFileName = GetBankDisplayName(targetKey)

	storageDir := GetStorageDir()
	absoluteReadPath := filepath.Join(storageDir, targetKey+".json")

	if bankData, err := loadBankDataCached(absoluteReadPath); err == nil {
		if bankData.DisplayName != "" {
			state.CurrentFileName = bankData.DisplayName
		}
		core.SyncQuestionsToState(state, bankData)
		LoadRecordsForCurrentBank(state)
		LoadPracticeRecordsFromLocal(state)
		fyne.CurrentApp().Preferences().SetString("LastOpenedBankKey", state.CurrentStorageKey)
	} else {
		fyne.CurrentApp().Preferences().SetString("LastOpenedBankKey", "")
	}
}

// ShowBankFileOpenDialog 打开并处理题库文件导入
func ShowBankFileOpenDialog(w fyne.Window, state *core.AppState, refreshHomeUI func()) {
	fileDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil || reader == nil {
			if err != nil {
				dialog.ShowError(err, w)
			}
			return
		}
		defer reader.Close()

		originalFileName := reader.URI().Name()
		if strings.TrimSpace(originalFileName) == "" {
			customElements.ShowCustomInformation("文件名无效", "上传的文件名不能为空", w)
			return
		}

		// 1. 文件类型白名单校验
		ext := strings.ToLower(filepath.Ext(originalFileName))
		allowedExts := map[string]bool{
			".xlsx": true,
			".xls":  true,
			".txt":  true,
			".json": true,
		}
		if !allowedExts[ext] {
			customElements.ShowCustomInformation("文件类型不支持", fmt.Sprintf("不支持的文件类型 [%s]，仅支持 .xlsx, .xls, .txt, .json 格式的文件。", ext), w)
			return
		}

		// 2. 文件大小限制 (最大 50MB)
		const maxFileSize = 50 * 1024 * 1024 // 50MB
		fileBytes, readErr := io.ReadAll(io.LimitReader(reader, maxFileSize+1))
		if readErr != nil {
			customElements.ShowCustomInformation("读取失败", fmt.Sprintf("无法读取文件 %s: %v", originalFileName, readErr), w)
			return
		}
		if int64(len(fileBytes)) > maxFileSize {
			customElements.ShowCustomInformation("文件过大", fmt.Sprintf("文件大小超过 50MB 限制（当前大小：%.2f MB）", float64(len(fileBytes))/(1024*1024)), w)
			return
		}
		if len(fileBytes) == 0 {
			customElements.ShowCustomInformation("文件为空", "上传的文件内容不能为空", w)
			return
		}

		storageDir := GetStorageDir()
		files, _ := os.ReadDir(storageDir)

		// 搜寻重复旧文件
		fileExt := filepath.Ext(originalFileName)
		baseName := strings.TrimSuffix(originalFileName, fileExt)
		searchPatterns := []string{"_" + originalFileName + "_", "_" + baseName + "_", "_" + originalFileName}

		var oldFileNames []string
		for _, f := range files {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".json") {
				for _, p := range searchPatterns {
					if strings.Contains(f.Name(), p) {
						oldFileNames = append(oldFileNames, f.Name())
						break
					}
				}
			}
		}

		// 执行保存与解析
		processAndSave := func(isNewAlias bool) {
			fileName := originalFileName

			if isNewAlias {
				fileName = GenerateUniqueBankFileName(storageDir, originalFileName)
			} else {
				for _, oldName := range oldFileNames {
					_ = os.Remove(filepath.Join(storageDir, oldName))
				}
			}

			progDialog := dialog.NewCustomWithoutButtons("读取中", widget.NewProgressBarInfinite(), w)
			progDialog.Show()
			defer progDialog.Hide()

			if strings.ToLower(filepath.Ext(fileName)) == ".xls" {
				if newBytes, convErr := parser.ConvertXlsToXlsxBytes(fileBytes); convErr == nil {
					fileBytes = newBytes
					fileName = baseName + ".xlsx"
				}
			}

			timestamp := time.Now().UnixMilli()
			fileExt := strings.ToLower(parser.GetFileExtension(fileName))
			storageKey := fmt.Sprintf("%sData_%s_%d", fileExt, fileName, timestamp)

			bankData, parseErr := parser.ParseBytesToBank(fileBytes, fileName, storageKey)
			if parseErr != nil {
				customElements.ShowCustomInformation("解析失败", fmt.Sprintf("无法解析文件 %s: %v", fileName, parseErr), w)
				return
			}

			jsonData, _ := json.Marshal(bankData)
			if err := AtomicWriteFileWithChecksum(filepath.Join(storageDir, storageKey+".json"), jsonData); err != nil {
				customElements.ShowCustomInformation("存储失败", fmt.Sprintf("无法存储文件 %s: %v", fileName, err), w)
				return
			}

			fyne.CurrentApp().Preferences().SetString("LastOpenedBankKey", storageKey)
			state.CurrentStorageKey = bankData.StorageKey
			state.CurrentFileName = bankData.DisplayName

			core.SyncQuestionsToState(state, bankData)
			RefreshLocalFilesList(state)
			refreshHomeUI()
		}

		if len(oldFileNames) > 0 {
			showConflictDialog(w, originalFileName, processAndSave)
		} else {
			processAndSave(false)
		}
	}, w)

	fileDialog.SetFilter(storage.NewExtensionFileFilter([]string{".xlsx", ".xls", ".txt", ".json"}))
	fileDialog.Show()
}

// ConflictResolutionChoice 表示用户对文件冲突的选择
type ConflictResolutionChoice int

const (
	ResolveOverwrite ConflictResolutionChoice = iota
	ResolveNewAlias
)

// FindExistingBankFiles 查找本地存储中与指定文件名冲突的题库文件
func FindExistingBankFiles(storageDir string, humanName string) []string {
	files, _ := os.ReadDir(storageDir)

	ext := filepath.Ext(humanName)
	baseName := strings.TrimSuffix(humanName, ext)
	searchPatterns := []string{"_" + humanName + "_", "_" + baseName + "_", "_" + humanName}

	var oldFileNames []string
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".json") {
			if strings.Contains(f.Name(), "错题") || strings.Contains(f.Name(), "收藏") || strings.Contains(f.Name(), "答题记录") {
				continue
			}

			for _, p := range searchPatterns {
				if strings.Contains(f.Name(), p) {
					if !strings.Contains(f.Name(), "_"+baseName+"(") && !strings.Contains(f.Name(), humanName+"(") {
						oldFileNames = append(oldFileNames, f.Name())
					}
					break
				}
			}
		}
	}

	return oldFileNames
}

// ShowFileConflictDialog 显示文件冲突对话框
func ShowFileConflictDialog(w fyne.Window, fileName string, onChoice func(choice ConflictResolutionChoice)) {
	var confirmDialog dialog.Dialog

	cancelBtn := widget.NewButton(" 取消 ", func() { confirmDialog.Hide() })

	overwriteBtn := widget.NewButton(" 覆盖 ", func() {
		confirmDialog.Hide()
		onChoice(ResolveOverwrite)
	})
	overwriteBtn.Importance = widget.DangerImportance

	addBtn := widget.NewButton(" 新增 ", func() {
		confirmDialog.Hide()
		onChoice(ResolveNewAlias)
	})
	addBtn.Importance = widget.HighImportance

	buttons := container.NewHBox(layout.NewSpacer(), cancelBtn, overwriteBtn, addBtn, layout.NewSpacer())
	msgLbl := widget.NewLabel(fmt.Sprintf("题库列表中已存在名为【%s】的文件。\n\n请选择接下来的操作：", fileName))
	msgLbl.Alignment = fyne.TextAlignCenter
	msgLbl.Wrapping = fyne.TextWrapWord

	content := container.NewVBox(
		msgLbl,
		container.NewGridWrap(fyne.NewSize(1, 20)),
		container.NewPadded(container.NewCenter(buttons)),
	)

	styledContent := container.NewStack(
		container.NewGridWrap(fyne.NewSize(300, 1)),
		container.NewPadded(content),
	)

	confirmDialog = dialog.NewCustomWithoutButtons("文件已存在", styledContent, w)
	confirmDialog.Show()
}

// GenerateUniqueBankFileName 根据原有文件名和存储目录，生成不重复的唯一副本文件名
func GenerateUniqueBankFileName(storageDir string, originalFileName string) string {
	files, _ := os.ReadDir(storageDir)
	ext := filepath.Ext(originalFileName)
	baseName := strings.TrimSuffix(originalFileName, ext)
	fileName := originalFileName

	for counter := 1; ; counter++ {
		testFileName := fmt.Sprintf("%s(%d)%s", baseName, counter, ext)
		testPattern := "_" + testFileName + "_"
		exists := false
		for _, f := range files {
			if !f.IsDir() && (strings.Contains(f.Name(), testPattern) || strings.Contains(f.Name(), "_"+testFileName)) {
				exists = true
				break
			}
		}
		if !exists {
			fileName = testFileName
			break
		}
	}
	return fileName
}

// OverwriteExistingBankFiles 覆盖现有的题库文件
func OverwriteExistingBankFiles(storageDir string, oldFileNames []string) error {
	for _, oldName := range oldFileNames {
		lfPath := filepath.Join(storageDir, oldName)
		if err := os.Remove(lfPath); err != nil {
			return fmt.Errorf("删除旧文件失败: %v", err)
		}
	}
	return nil
}

func showConflictDialog(w fyne.Window, fileName string, onChoice func(isNewAlias bool)) {
	ShowFileConflictDialog(w, fileName, func(choice ConflictResolutionChoice) {
		onChoice(choice == ResolveNewAlias)
	})
}

// LoadRecordsForCurrentBank loads both wrong set and favorite set for the current bank.
func LoadRecordsForCurrentBank(state *core.AppState) {
	wrong := LoadSetFromLocal(state, "错题集")
	fav := LoadSetFromLocal(state, "收藏集")
	state.SetsMu.Lock()
	state.WrongSet = wrong
	state.FavSet = fav
	state.SetsMu.Unlock()
}

// LoadSetFromLocal loads a set from the corresponding JSON file.
func LoadSetFromLocal(state *core.AppState, suffix string) map[string]bool {
	resultSet := make(map[string]bool)
	if state.CurrentFileName == "" {
		return resultSet
	}

	fileName := state.CurrentFileName + "_" + suffix + ".json"
	storageDir := GetStorageDir()
	absolutePath := filepath.Join(storageDir, fileName)

	bytesData, err := ReadFileWithChecksum(absolutePath)
	if err != nil {
		return resultSet
	}

	var idList []int
	if err := json.Unmarshal(bytesData, &idList); err != nil {
		slog.Warn("parse file failed, file may be corrupted", "file", fileName, "err", err)
	} else {
		for _, id := range idList {
			resultSet[strconv.Itoa(id)] = true
		}
	}
	return resultSet
}

// LoadPracticeRecordsFromLocal loads ModeRecords and ModeIndices from disk.
func LoadPracticeRecordsFromLocal(state *core.AppState) {
	if state.CurrentFileName == "" {
		state.ModeMu.Lock()
		state.ModeRecords = make(map[string]map[string]string)
		state.ModeIndices = make(map[string]int)
		state.ModeMu.Unlock()
		return
	}

	fileName := state.CurrentFileName + "_答题记录.json"
	storageDir := GetStorageDir()
	absolutePath := filepath.Join(storageDir, fileName)

	bytesData, err := ReadFileWithChecksum(absolutePath)
	if err != nil {
		state.ModeMu.Lock()
		state.ModeRecords = make(map[string]map[string]string)
		state.ModeIndices = make(map[string]int)
		state.ModeMu.Unlock()
		return
	}

	var storageData PracticeStorageData
	err = json.Unmarshal(bytesData, &storageData)
	state.ModeMu.Lock()
	if err == nil && storageData.Records != nil {
		state.ModeRecords = storageData.Records
		if storageData.Indices != nil {
			state.ModeIndices = storageData.Indices
		} else {
			state.ModeIndices = make(map[string]int)
		}
	} else {
		var oldRecords map[string]map[string]string
		err = json.Unmarshal(bytesData, &oldRecords)
		if err != nil {
			slog.Warn("parse records failed, using empty records", "file", fileName, "err", err)
			state.ModeRecords = make(map[string]map[string]string)
		} else if oldRecords == nil {
			state.ModeRecords = make(map[string]map[string]string)
		} else {
			state.ModeRecords = oldRecords
		}
		state.ModeIndices = make(map[string]int)
	}

	if state.Title != "" && state.ModeRecords[state.Title] != nil {
		state.PracticeRecordsMu.Lock()
		state.PracticeRecords = state.ModeRecords[state.Title]
		state.PracticeRecordsMu.Unlock()
	}

	if state.Title != "" && state.ModeIndices != nil {
		state.Index = state.ModeIndices[state.Title]
	}
	state.ModeMu.Unlock()
}
