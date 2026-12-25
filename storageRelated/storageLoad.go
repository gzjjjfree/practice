package storageRelated

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
// read from, so repeated lookups (list rendering, bank switching, search page)
// skip re-reading and re-unmarshalling unchanged files.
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

// LoadBankDataCached reads and parses the bank JSON at absPath, reusing a cached
// parse while the file's modTime and size are unchanged. Returns an error when the
// file is missing or unparseable; the cached entry is only stored on full success.
// The returned *parser.BankData is shared READ-ONLY across callers (search page,
// bank switching, display-name lookup) and must not be mutated. Safe for concurrent
// use; intended for off-UI-thread callers such as the search collection goroutine.
func LoadBankDataCached(absPath string) (*parser.BankData, error) {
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
	bankData, err := LoadBankDataCached(absoluteReadPath)
	if err != nil {
		// 读取/解析失败时回退到文件名，但必须留痕，避免损坏题库被静默忽略、无从排查。
		slog.Warn("failed to load bank file for display name, falling back to file name", "file", absoluteReadPath, "err", err)
		return parser.ExtractFileName(storageKey)
	}
	if bankData.DisplayName != "" {
		return bankData.DisplayName
	}
	return parser.ExtractFileName(storageKey)
}

// LoadAndRenderBank 从本地加载指定题库并刷新界面状态。
//
// 读取与解析在临时数据上完成，题库标识只有在加载成功后才更新：失败时保留
// 当前题库的题目与练习会话，避免"新题库标识 + 旧题目"的不一致状态。
// 成功时先完整重置练习会话（Questions/CurrentList/Index/ModeRecords/记录等），
// 再写入新题目，防止旧题库的会话数据残留或污染新题库的答题记录（见
// ResetPracticeSession 的文档与 storageRelated 的切换站点回归测试）。
func LoadAndRenderBank(w fyne.Window, state *core.AppState, targetKey string) {
	storageDir := GetStorageDir()
	absoluteReadPath := filepath.Join(storageDir, targetKey+".json")

	bankData, err := LoadBankDataCached(absoluteReadPath)
	if err != nil {
		// 题库文件缺失/损坏时题目无法恢复，保留当前题库与会话状态，不更新
		// CurrentStorageKey/CurrentFileName，UI 仍指向旧题库。
		slog.Warn("failed to load bank file, keeping current bank", "target", targetKey, "file", absoluteReadPath, "err", err)
		return
	}

	displayName := bankData.DisplayName
	if displayName == "" {
		displayName = GetBankDisplayName(targetKey)
	}

	state.CurrentStorageKey = targetKey
	state.CurrentFileName = displayName

	// 先重置会话再写入新题目（顺序守住：ResetPracticeSession 会清空 Questions，
	// 若反过来先同步新题目再重置，新题目会被清掉）。
	state.ResetPracticeSession()
	core.SyncQuestionsToState(state, bankData)

	LoadRecordsForCurrentBank(state)
	LoadPracticeRecordsFromLocal(state)
	fyne.CurrentApp().Preferences().SetString("LastOpenedBankKey", state.CurrentStorageKey)
}

// ShowBankFileOpenDialog 打开并处理题库文件导入
func ShowBankFileOpenDialog(w fyne.Window, state *core.AppState, refreshHomeUI func()) {
	fileDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil || reader == nil {
			if err != nil {
				// 弹窗前留痕：文件选择对话框故障必须落日志，避免静默失败。
				slog.Error("file open dialog failed", "err", err)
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
			// 弹窗前留痕：读取失败属于系统故障，必须落日志便于线上诊断。
			slog.Error("failed to read uploaded file", "file", originalFileName, "err", readErr)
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
		files, readDirErr := os.ReadDir(storageDir)
		if readDirErr != nil {
			// 无法列出存储目录即无法判断是否存在同名题库；若继续保存会绕过
			// 冲突检测而产生重复文件，故中止导入并留痕。
			slog.Error("failed to list storage directory for bank import conflict detection", "dir", storageDir, "err", readDirErr)
			customElements.ShowCustomInformation("无法保存", fmt.Sprintf("无法读取题库目录 %s，已取消导入以避免生成重复文件：%v", storageDir, readDirErr), w)
			return
		}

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
				// 弹窗前留痕：解析失败通常意味着文件损坏/格式不符，必须落日志。
				slog.Error("failed to parse uploaded file", "file", fileName, "storageKey", storageKey, "err", parseErr)
				customElements.ShowCustomInformation("解析失败", fmt.Sprintf("无法解析文件 %s: %v", fileName, parseErr), w)
				return
			}

			jsonData, marshalErr := json.Marshal(bankData)
			if marshalErr != nil {
				// 序列化失败前先中止写入，避免落盘空数据或半截文件。
				slog.Error("failed to marshal bank data before storage", "file", fileName, "storageKey", storageKey, "err", marshalErr)
				customElements.ShowCustomInformation("存储失败", fmt.Sprintf("无法序列化题库 %s：%v", fileName, marshalErr), w)
				return
			}
			if err := AtomicWriteFileWithChecksum(filepath.Join(storageDir, storageKey+".json"), jsonData); err != nil {
				// 弹窗前留痕：写盘失败属于系统故障，必须落日志便于线上诊断。
				slog.Error("failed to store uploaded bank file", "file", fileName, "storageKey", storageKey, "err", err)
				customElements.ShowCustomInformation("存储失败", fmt.Sprintf("无法存储文件 %s: %v", fileName, err), w)
				return
			}

			// 新文件成功落盘后才删除旧文件（覆盖语义）。此前任一步（解析/序列化/
			// 写盘）失败时旧题库文件完整保留，杜绝"先删后写"造成的数据丢失窗口。
			// 删除失败仅留痕：新旧文件并存，旧数据不丢失，用户可在题库列表中辨别。
			if !isNewAlias {
				for _, oldName := range oldFileNames {
					if err := os.Remove(filepath.Join(storageDir, oldName)); err != nil {
						slog.Error("failed to remove old bank file after overwrite", "file", oldName, "err", err)
						continue
					}
				}
			}

			fyne.CurrentApp().Preferences().SetString("LastOpenedBankKey", storageKey)
			state.CurrentStorageKey = bankData.StorageKey
			state.CurrentFileName = bankData.DisplayName
			// 切换题库：完整重置会话级状态，避免旧题库的
			// ModeRecords/ModeIndices/Title/UserAnswers/Submitted 残留后被
			// SavePracticeProgress 写进新题库的答题记录文件（参见 correct.go:1264-1266）。
			state.ResetPracticeSession()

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
//
// The file stores Question.ID strings verbatim, including non-numeric IDs such as
// UUIDs. Legacy files written before that (a []int array) are still accepted: an
// unmarshal into []string that fails is retried as []int and converted.
//
// 损坏保护：文件存在但读取/校验/解析失败时，先将原文件隔离改名（.corrupt.*）
// 保留原始字节，再返回空集合——否则后续保存会直接覆盖原路径，损坏数据被永久
// 覆盖丢失。文件缺失（正常情况）不隔离。
func LoadSetFromLocal(state *core.AppState, suffix string) map[string]bool {
	resultSet := make(map[string]bool)

	// 边界清洗：CurrentFileName 可能来自题库文件内容/服务器数据，含分隔符/".."
	// 时直接拼接会逃逸存储目录；清洗后为空（无效名称）时返回空集合。
	absolutePath := shadowFilePath(state.CurrentFileName, suffix)
	if absolutePath == "" {
		return resultSet
	}
	fileName := filepath.Base(absolutePath)

	bytesData, err := ReadFileWithChecksum(absolutePath)
	if err != nil {
		// 影子文件缺失属正常情况（尚未记录过错题/收藏），仅当文件存在但
		// 读取/校验失败时留痕，避免损坏文件被静默当作空集合。
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("failed to read set file, treating as empty", "file", fileName, "err", err)
			// 文件存在但损坏：隔离保留原始字节，防止后续保存覆盖原路径后
			// 数据永久丢失（可人工从 .corrupt 文件恢复）。
			quarantineCorruptFile(absolutePath)
		}
		return resultSet
	}

	var idList []string
	if err := json.Unmarshal(bytesData, &idList); err != nil {
		// Backwards compatibility: older builds persisted []int.
		var numericIDs []int
		if err2 := json.Unmarshal(bytesData, &numericIDs); err2 != nil {
			slog.Warn("parse file failed, file may be corrupted", "file", fileName, "err", err2)
			// 新旧格式均解析失败：按损坏文件隔离，保留原始字节。
			quarantineCorruptFile(absolutePath)
		} else {
			idList = make([]string, 0, len(numericIDs))
			for _, id := range numericIDs {
				idList = append(idList, strconv.Itoa(id))
			}
		}
	}

	for _, id := range idList {
		resultSet[id] = true
	}
	return resultSet
}

// LoadPracticeRecordsFromLocal loads ModeRecords and ModeIndices from disk.
//
// 损坏保护：同 LoadSetFromLocal——文件存在但读取/校验/解析失败时先隔离改名
// （.corrupt.*）保留原始字节再使用空记录，防止后续保存覆盖原路径后数据永久
// 丢失。文件缺失（正常情况）不隔离。
func LoadPracticeRecordsFromLocal(state *core.AppState) {
	// 边界清洗：CurrentFileName 可能来自题库文件内容/服务器数据，含分隔符/".."
	// 时直接拼接会逃逸存储目录；清洗后为空（无效名称）时按无记录处理。
	absolutePath := shadowFilePath(state.CurrentFileName, "答题记录")
	if absolutePath == "" {
		state.ModeMu.Lock()
		state.ModeRecords = make(map[string]map[string]string)
		state.ModeIndices = make(map[string]int)
		state.ModeMu.Unlock()
		return
	}
	fileName := filepath.Base(absolutePath)

	bytesData, err := ReadFileWithChecksum(absolutePath)
	if err != nil {
		// 答题记录文件缺失属正常情况（尚未作答），仅当文件存在但
		// 读取/校验失败时留痕，避免损坏文件被静默当作空记录。
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("failed to read records file, using empty records", "file", fileName, "err", err)
			// 文件存在但损坏：隔离保留原始字节，防止后续保存覆盖原路径后
			// 数据永久丢失（可人工从 .corrupt 文件恢复）。
			quarantineCorruptFile(absolutePath)
		}
		state.ModeMu.Lock()
		state.ModeRecords = make(map[string]map[string]string)
		state.ModeIndices = make(map[string]int)
		state.ModeMu.Unlock()
		return
	}

	var storageData PracticeStorageData
	err = json.Unmarshal(bytesData, &storageData)
	useNewFormat := err == nil && storageData.Records != nil

	// 兼容旧格式：顶层直接是 map[string]map[string]string。
	var oldRecords map[string]map[string]string
	corrupted := false
	if !useNewFormat {
		if err := json.Unmarshal(bytesData, &oldRecords); err != nil {
			slog.Warn("parse records failed, using empty records", "file", fileName, "err", err)
			corrupted = true
		}
	}

	state.ModeMu.Lock()
	if useNewFormat {
		state.ModeRecords = storageData.Records
		if storageData.Indices != nil {
			state.ModeIndices = storageData.Indices
		} else {
			state.ModeIndices = make(map[string]int)
		}
	} else {
		if corrupted || oldRecords == nil {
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

	// 损坏文件隔离：不持锁做磁盘操作（与全项目"锁内不落盘"约定一致），
	// 锁释放后改名保留原始字节。
	if corrupted {
		quarantineCorruptFile(absolutePath)
	}
}
