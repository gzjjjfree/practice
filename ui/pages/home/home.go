package home

import (
	"fmt"
	"image/color"
	"log/slog"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/export"
	"github.com/gzjjjfree/practice/gz_theme"
	"github.com/gzjjjfree/practice/storageRelated"
	"github.com/gzjjjfree/practice/ui/pages/home/managementRelated"
	"github.com/gzjjjfree/practice/ui/pages/home/practiceRelated"
)

// ShowHome 渲染首页，包含题库操作按钮和已存储文件列表。
func ShowHome(w fyne.Window, state *core.AppState) {
	var refreshHomeUI func()

	makeCustomGridBtn := func(icon, text string, action func()) fyne.CanvasObject {
		// 将 width 传入 0 或父容器宽度，去除外部 NewCenter 包裹，使其填充 Grid 单元格[cite: 1]
		btn := customElements.NewButton(customElements.ButtonSpec{
			Text:        text + " " + icon,
			Width:       0, // 宽设置为 0，让布局自适应或直接在 NewButton 内改用 Stack 填充[cite: 1, 2]
			Height:      core.NavButtonHeight,
			TextColor:   core.HexColor(core.TextBodyColor),
			BgColor:     core.HexColor(core.CardBgColor),
			StrokeColor: core.HexColor(core.BorderMediumColor),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeButton,
			Bold:        false,
			Disabled:    false,
			Align:       fyne.TextAlignCenter,
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped:    action,
		})
		return btn
	}

	grid := container.NewGridWithColumns(3)

	grid.Add(makeCustomGridBtn("📁", "读取", func() {
		storageRelated.ShowBankFileOpenDialog(w, state, refreshHomeUI)
	}))

	grid.Add(makeCustomGridBtn("📤", "导出", func() {
		if len(state.Questions) == 0 {
			customElements.ShowCustomInformation("提示", "请先导入题库", w)
			return
		}

		// 触发导出格式选择弹窗
		export.ShowExportDialog(w, state)
	}))

	grid.Add(makeCustomGridBtn("🗑️", "删除", func() {
		if state.CurrentStorageKey == "" {
			customElements.ShowCustomInformation("提示", "当前未选中任何题库", w)
			return
		}
		customElements.ShowCustomConfirm(
			"提示",
			"确定",
			"取消",
			customElements.NewCenterRichText("确定要删除当前题库吗？"),
			func(confirm bool) bool {
				if confirm {
					DeleteBank(w, state)
					refreshHomeUI()
				}
				return true
			}, w)
	}))

	grid.Add(makeCustomGridBtn("📚", "顺序练习", func() {
		if len(state.Questions) == 0 {
			customElements.ShowCustomInformation("提示", "请先导入题库", w)
			return
		}
		practiceRelated.ShowTypeSelection(w, state, "顺序练习", func() { ShowHome(w, state) })
	}))

	grid.Add(makeCustomGridBtn("🎲", "随机练习", func() {
		if len(state.Questions) == 0 {
			customElements.ShowCustomInformation("提示", "请先导入题库", w)
			return
		}
		practiceRelated.ShowTypeSelection(w, state, "随机练习", func() { ShowHome(w, state) })
	}))

	grid.Add(makeCustomGridBtn("📝", "修正题目", func() {
		if state.CurrentStorageKey == "" {
			customElements.ShowCustomInformation("提示", "请先选择或创建一个题库", w)
			return
		}
		practiceRelated.ShowTypeSelection(w, state, "修正题目", func() { ShowHome(w, state) })
	}))

	grid.Add(makeCustomGridBtn("❌", "错题练习", func() {
		if len(state.Questions) == 0 {
			customElements.ShowCustomInformation("提示", "请先导入题库", w)
			return
		}

		state.SetsMu.Lock()
		hasWrong := len(state.WrongSet) > 0
		state.SetsMu.Unlock()
		if !hasWrong {
			customElements.ShowCustomInformation("提示", "本题库没有错题集", w)
			return
		}
		practiceRelated.ShowTypeSelection(w, state, "错题练习", func() { ShowHome(w, state) })

	}))

	grid.Add(makeCustomGridBtn("⭐", "收藏练习", func() {
		if len(state.Questions) == 0 {
			customElements.ShowCustomInformation("提示", "请先导入题库", w)
			return
		}

		state.SetsMu.Lock()
		hasFav := len(state.FavSet) > 0
		state.SetsMu.Unlock()
		if !hasFav {
			customElements.ShowCustomInformation("提示", "本题库没有收藏集", w)
			return
		}
		practiceRelated.ShowTypeSelection(w, state, "收藏练习", func() { ShowHome(w, state) })

	}))

	grid.Add(makeCustomGridBtn("🔍", "搜索题库", func() {
		if len(state.Questions) == 0 {
			customElements.ShowCustomInformation("提示", "请先导入题库", w)
			return
		}

		practiceRelated.ShowSearchPage(w, state, func() {
			ShowHome(w, state)
		})
	}))

	// New feature entry buttons — only visible for admin and above
	if state.IsAdmin {
		grid.Add(makeCustomGridBtn("👥", "用户管理", func() {
			managementRelated.ShowUserManage(w, state, func() {
				ShowHome(w, state)
			})
		}))
	}

	// Login/Logout button — 顶部全宽栏。
	// topLoginBar 与其内部按钮行 loginBarRow 只创建一次、绝不重新赋值：
	// updateTopLoginBar 仅原位重建按钮行内容，homeContentBox 持有的引用始终
	// 有效，刷新不再依赖子对象位置索引（原 Objects[1] 补丁在容器重排后会
	// 静默失效）。
	// 修复重点：改用标准的 HBox 配合透明矩形作为间隔，防止网格高度压缩崩塌
	loginBarRow := container.NewGridWithColumns(3)
	topLoginBar := container.NewBorder(loginBarRow, nil, nil, nil, layout.NewSpacer())

	updateTopLoginBar := func() {
		loginBarRow.Objects = nil

		// All logged-in users can access "题库管理"
		bankManageBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        "题库管理",
			Width:       0,
			Height:      core.ActionBtnHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor(core.ColorSelectedBorder),
			StrokeColor: core.HexColor(core.BtnSecondaryBg),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeSubtitle,
			Bold:        true,
			Disabled:    false,
			Align:       fyne.TextAlignCenter,
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				managementRelated.ShowBankManage(w, state, func() {
					ShowHome(w, state)
				})
			},
		})

		loginBarRow.Add(bankManageBtn)

		if state.IsAdmin {
			// Admin: show "推送考试" button
			pushExamBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        "推送考试",
				Width:       0,
				Height:      core.ActionBtnHeight,
				TextColor:   core.HexColor(core.CardBgColor),
				BgColor:     core.HexColor("#8C27B0"),
				StrokeColor: core.HexColor("#8C27B0"),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeSubtitle,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter,
				Wrap:        fyne.TextWrapOff,     // 👈 不换行
				Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
				OnTapped: func() {

					managementRelated.ShowAdminExamCreate(w, state, func() {
						ShowHome(w, state)
					})
				},
			})
			loginBarRow.Add(pushExamBtn)
		} else {
			// Regular user: show "我的考试" button
			myExamsBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        "我的考试",
				Width:       0,
				Height:      core.ActionBtnHeight,
				TextColor:   core.HexColor(core.CardBgColor),
				BgColor:     core.HexColor("#4CAF50"),
				StrokeColor: core.HexColor("#4CAF50"),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeSubtitle,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter,
				Wrap:        fyne.TextWrapOff,     // 👈 不换行
				Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
				OnTapped: func() {
					managementRelated.ShowMyExams(w, state, func() {
						ShowHome(w, state)
					})
				},
			})
			loginBarRow.Add(myExamsBtn)
		}

		logoutBtn := customElements.NewButton(customElements.ButtonSpec{
			Text:        "退出 (" + core.TruncateUsername(state.Username) + ")",
			Width:       0,
			Height:      core.ActionBtnHeight,
			TextColor:   core.HexColor(core.CardBgColor),
			BgColor:     core.HexColor("#FF6B6B"),
			StrokeColor: core.HexColor("#FF6B6B"),
			StrokeWidth: core.StrokeMedium,
			TextSize:    core.FontSizeSmall,
			Bold:        true,
			Disabled:    false,
			Align:       fyne.TextAlignCenter,
			Wrap:        fyne.TextWrapOff,     // 👈 不换行
			Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
			OnTapped: func() {
				customElements.ShowCustomConfirm(
					"提示",
					"确定",
					"取消",
					customElements.NewCenterRichText("确定要退出登录吗？"),
					func(confirm bool) bool {
						if confirm {
							state.Logout(func(success bool, msg string) {
								if success {
									// Re-render the login page so the user sees it after logout
									ShowLoginPage(w, state, func() {
										ShowHome(w, state)
									})
								} else {
									customElements.ShowCustomInformation("错误", msg, w)
								}
							})
						}
						return true
					}, w)
			},
		})

		loginBarRow.Add(logoutBtn)

		loginBarRow.Refresh()
	}

	// Initialize login UI state
	updateTopLoginBar()

	currentFileTitleLbl := widget.NewLabelWithStyle("当前选中的题库:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	currentFileNameLbl := widget.NewLabel("未选择题库")
	currentFileNameLbl.TextStyle = fyne.TextStyle{Italic: true}
	currentFileNameLbl.Wrapping = fyne.TextWrapBreak

	listTitle := widget.NewLabelWithStyle("已存储的文件列表 (点击切换):", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})

	fileListContainer := container.NewVBox()

	// 1. 创建原生的 Scroll 容器
	scrollList := container.NewScroll(fileListContainer)

	// 2. 使用局部无阴影主题包裹
	customTheme := &gz_theme.NoShadowTheme{Theme: theme.DefaultTheme()}
	noShadowScrollWrapper := container.NewThemeOverride(scrollList, customTheme)

	homeContentBox := container.NewVBox(
		customElements.GetTitle(),
		topLoginBar,
		widget.NewSeparator(),
		grid,
		widget.NewSeparator(),
		currentFileTitleLbl,
		currentFileNameLbl,
		widget.NewSeparator(),
		listTitle,
		noShadowScrollWrapper,
	)

	bottomPadding := canvas.NewRectangle(color.Transparent)
	bottomPadding.SetMinSize(fyne.NewSize(0, core.BottomPaddingHeight))

	mainLayout := container.NewBorder(layout.NewSpacer(), bottomPadding, nil, nil, homeContentBox)

	refreshHomeUI = func() {
		// 原位重建登录栏内容即可：topLoginBar/loginBarRow 是稳定引用，
		// homeContentBox 无需（也不应）按位置索引替换子对象。
		updateTopLoginBar()

		homeContentBox.Refresh()

		if state.CurrentFileName != "" {
			currentFileNameLbl.SetText("📂 " + state.CurrentFileName)
		} else {
			currentFileNameLbl.SetText("未选择题库")
		}

		totalCount := len(state.StoredFiles)
		listTitle.SetText(fmt.Sprintf("已存储的文件列表 (当前有 %d 个本地文件):", totalCount))

		fileListContainer.Objects = nil

		if totalCount == 0 {
			noDataText := canvas.NewText("⚠️ 暂无本地存储题库 (手机环境无缓存)", core.HexColor(core.ColorWrongBorder))
			noDataText.Alignment = fyne.TextAlignCenter
			fileListContainer.Add(noDataText)
		}

		for _, key := range state.StoredFiles {
			fileKey := key
			showName := storageRelated.GetBankDisplayName(fileKey)

			textColor, bgColor, strokeColor := bankRowColors(fileKey == state.CurrentStorageKey)

			clickableRow := customElements.NewButton(customElements.ButtonSpec{
				Text:        "📄  " + showName,
				Width:       -1,
				Height:      core.FileListItemHeight,
				TextColor:   core.HexColor(textColor),
				BgColor:     core.HexColor(bgColor),
				StrokeColor: core.HexColor(strokeColor),
				StrokeWidth: core.StrokeMedium,
				TextSize:    core.FontSizeSmall,
				Bold:        false,
				Disabled:    false,
				Align:       fyne.TextAlignLeading,
				Wrap:        fyne.TextWrapBreak,
				Truncation:  fyne.TextTruncateOff,
				OnTapped: func() {
					storageRelated.LoadAndRenderBank(w, state, fileKey)
					refreshHomeUI()
				},
			})

			mLeft := canvas.NewRectangle(color.Transparent)
			mLeft.SetMinSize(fyne.NewSize(3, 0))

			mRight := canvas.NewRectangle(color.Transparent)
			mRight.SetMinSize(fyne.NewSize(8, 0))

			itemWithMargin := container.NewBorder(nil, nil, mLeft, mRight, clickableRow)
			fileListContainer.Add(itemWithMargin)
		}

		// =================【核心修复逻辑】=================
		// 计算列表内容的自然渲染高度（包含行间距）
		contentRealHeight := float32(totalCount) * (core.FileListItemHeight + 4)
		if totalCount == 0 {
			contentRealHeight = 40.0
		}

		if contentRealHeight > core.MaxFileListHeight {
			// 情况 A：文件太多，超过最大高度限制，限制滚动框高度并开启垂直滚动
			scrollList.SetMinSize(fyne.NewSize(0, core.MaxFileListHeight))
			scrollList.Direction = container.ScrollVerticalOnly
		} else {
			// 情况 B：空间充裕或文件较少，将 MinSize 设置为内容的真实高度（不挤压不限制），
			// 并将 Direction 设为 ScrollNone，彻底切断底层手势响应，不再有任何滑动/拖拽感！
			scrollList.SetMinSize(fyne.NewSize(0, contentRealHeight))
			scrollList.Direction = container.ScrollNone
		}
		// =================================================

		fileListContainer.Refresh()
		scrollList.Refresh()
		mainLayout.Refresh()
	}

	refreshHomeUI()

	wBackground := canvas.NewRectangle(core.HexColor(core.PageBgColor))

	wRootLayout := container.NewStack(
		wBackground,
		container.NewPadded(mainLayout),
	)

	w.SetContent(wRootLayout)
}

// bankRowColors 返回已存储文件列表中单行的文字/背景/描边颜色：
// 当前选中的题库行使用高亮配色，其余行使用弱化配色。
func bankRowColors(selected bool) (textColor, bgColor, strokeColor string) {
	if selected {
		return core.TextPrimaryColor, core.ColorSelectedBg, core.ColorSelectedBorder
	}
	return core.TextHintColor, core.CardBgColor, core.BorderLightColor
}

// DeleteBank 执行删除题库并智能切换游标到下一个题库。
func DeleteBank(w fyne.Window, state *core.AppState) {
	targetStorageKey := state.CurrentStorageKey
	targetIndex := -1
	for i, key := range state.StoredFiles {
		if key == targetStorageKey {
			targetIndex = i
			break
		}
	}

	if targetIndex == -1 {
		return
	}

	// 删除题库前冲刷待执行的防抖保存：防抖任务捕获的是调度时的题库快照（含被删
	// 题库名），若不先落盘就删除影子文件，迟到的保存回调会在删除之后触发，把数据
	// 写回（重建）被删题库的 {名称}_答题记录.json / _错题集.json，产生孤儿文件。
	// 冲刷同步等待所有待执行/在途写入完成，之后再删除影子文件即杜绝重建。
	storageRelated.FlushPendingSaves()

	storageDir := storageRelated.GetStorageDir()

	// 影子文件以题库显示名命名（{名称}_错题集.json 等），显示名必须从被删除的
	// 题库文件本身（targetStorageKey）推导，且要在删除题库文件之前读取。
	// state.CurrentFileName 是可变全局状态：考试详情等流程会把它改写为其他题库
	// 的名字，改名流程部分失败时也可能残留旧名——按它做前缀清理会误删显示名
	// 相近的其他题库的影子文件，或让本题库的影子文件成为孤儿。
	shadowName := storageRelated.GetBankDisplayName(targetStorageKey)

	err := os.Remove(filepath.Join(storageDir, targetStorageKey+".json"))
	if err != nil && !os.IsNotExist(err) {
		// 弹窗前留痕：题库文件删除失败属于系统故障，必须落日志便于线上诊断。
		slog.Error("failed to delete bank file", "file", targetStorageKey, "err", err)
		dialog.ShowInformation("删除错误", fmt.Sprintf("删除题库错误: %v\n", err), w)
		return
	}

	// 按精确文件名删除影子文件（错题集/收藏集/答题记录），不再前缀扫描目录。
	storageRelated.DeleteShadowFiles(shadowName)

	state.StoredFiles = append(state.StoredFiles[:targetIndex], state.StoredFiles[targetIndex+1:]...)

	if len(state.StoredFiles) > 0 {
		var nextBankKey string

		if targetIndex < len(state.StoredFiles) {
			nextBankKey = state.StoredFiles[targetIndex]
		} else {
			nextBankKey = state.StoredFiles[len(state.StoredFiles)-1]
		}

		storageRelated.LoadAndRenderBank(w, state, nextBankKey)

	} else {
		state.CurrentStorageKey = ""
		state.CurrentFileName = "未选择题库"
		// 完整重置会话：清空 Questions/CurrentList（ModeMu 内，避免与后台自动跳转
		// 协程竞争）及 ModeRecords/ModeIndices/Title/UserAnswers/Submitted/WrongSet/
		// FavSet，杜绝被删题库的会话残留。此前仅清 Questions/CurrentList，ModeRecords
		// 等残留若被后续保存写进"未选择题库"影子文件即造成污染。ResetPracticeSession
		// 开头的冲刷在 DeleteBank 入口已执行过，此处为 no-op。
		state.ResetPracticeSession()

		// 务必同步清空偏好记录，防止下次打开 APP 时报错。
		// fyne.CurrentApp() 在 headless/测试上下文可能为 nil，须防护避免 panic。
		if app := fyne.CurrentApp(); app != nil {
			app.Preferences().SetString("LastOpenedBankKey", "")
		}

	}
}
