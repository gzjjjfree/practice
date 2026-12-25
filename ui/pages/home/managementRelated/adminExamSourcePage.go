package managementRelated

import (
	"encoding/json"
	"fmt"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
	"github.com/gzjjjfree/practice/storageRelated"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ==================== Step 1: 题库来源选择 ====================

// buildSourcePage 构建题库来源选择页面，包含本地题库和服务器题库两个按钮。
//
// 功能说明：
// 构建考试创建向导的第一步页面，允许用户选择题库来源：本地题库或服务器题库。
// 点击“本地题库”按钮会弹出本地题库选择对话框，从本地文件加载题库数据；
// 点击“服务器题库”按钮会切换到服务器题库来源模式。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - w: fyne.Window，当前窗口对象，用于显示对话框。
//   - state: *core.AppState，全局应用状态对象。
//
// 返回值：
//   - fyne.CanvasObject：题库来源选择页面的UI容器对象。
func buildSourcePage(ws *AdminExamCreateState, w fyne.Window, state *core.AppState) fyne.CanvasObject {
	var localBtn, serverBtn *customElements.CustomButton

	// 本地题库按钮（标识符：localBtn，名称："本地题库"）：点击后弹出本地题库选择对话框，从本地文件加载题库数据供用户选择题目。
	localBtn = customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminLocalBankBtnLabel,
		Width:       core.BtnLargeWidth,
		Height:      core.BtnLargeHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: core.AdminButtonStrokeWidth,
		TextSize:    core.AdminLocalBtnFontSize,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			storageDir := storageRelated.GetStorageDir()
			files, err := os.ReadDir(storageDir)
			if err != nil {
				// 弹窗前留痕：存储目录读取失败属于系统故障，必须落日志便于线上诊断。
				slog.Error("failed to read storage dir for local bank list", "dir", storageDir, "err", err)
				customElements.ShowCustomInformation(core.AdminErrorText, core.AdminReadFileErrMsg+err.Error(), w)
				return
			}

			type LocalBankItem struct {
				Key       string
				Timestamp int64
			}

			var fileList []LocalBankItem
			for _, f := range files {
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				if strings.Contains(f.Name(), core.BankExcludeSubstring1) ||
					strings.Contains(f.Name(), core.BankExcludeSubstring2) ||
					strings.Contains(f.Name(), core.BankExcludeSubstring3) {
					continue
				}
				name := strings.TrimSuffix(f.Name(), ".json")

				if !strings.HasPrefix(name, core.BankFilePrefixXlsx) &&
					!strings.HasPrefix(name, core.BankFilePrefixXls) &&
					!strings.HasPrefix(name, core.BankFilePrefixTxt) &&
					!strings.HasPrefix(name, core.BankFilePrefixTxts) &&
					!strings.HasPrefix(name, core.BankFilePrefixJson) {
					continue
				}

				parts := strings.Split(name, "_")
				if len(parts) >= 3 {
					tsStr := parts[len(parts)-1]
					ts, _ := strconv.ParseInt(tsStr, 10, 64)
					fileList = append(fileList, LocalBankItem{Key: name, Timestamp: ts})
				} else {
					fileList = append(fileList, LocalBankItem{Key: name, Timestamp: time.Now().UnixNano() / int64(time.Millisecond)})
				}
			}

			if len(fileList) == 0 {
				customElements.ShowCustomInformation(core.AdminInfoText, core.AdminNoLocalBankMsg, w)
				return
			}

			sort.Slice(fileList, func(i, j int) bool {
				return fileList[i].Timestamp > fileList[j].Timestamp
			})

			selectLabel := widget.NewLabel(core.AdminSelectLocalBankMsg)
			selectLabel.Wrapping = fyne.TextWrapWord
			selectLabel.TextStyle = fyne.TextStyle{Bold: true}

			var checkObjs []fyne.CanvasObject
			var checkedKeys []string
			for _, item := range fileList {
				showName := parser.ExtractFileName(item.Key)
				cb := widget.NewCheck(showName, func(checked bool) {
					if checked {
						checkedKeys = append(checkedKeys, item.Key)
					} else {
						for j, k := range checkedKeys {
							if k == item.Key {
								checkedKeys = append(checkedKeys[:j], checkedKeys[j+1:]...)
								break
							}
						}
					}
				})
				checkObjs = append(checkObjs, cb)
			}

			checkVBox := container.NewVBox(checkObjs...)
			checkScroll := container.NewVScroll(checkVBox)
			checkScroll.SetMinSize(fyne.NewSize(core.LocalBankDialogWidth, core.LocalBankDialogHeight))

			var selDialog dialog.Dialog
			// 确认选择按钮（标识符：confirmBtn，名称："确认"）：确认选中的本地题库并加载题目数据到本地题库列表中。
			confirmBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        core.AdminConfirmText,
				Width:       core.DialogActionBtnWidth,
				Height:      core.DialogActionBtnHeight,
				TextColor:   core.HexColor(core.CardBgColor),
				BgColor:     core.HexColor(core.BtnPrimaryBg),
				StrokeColor: core.HexColor(core.BtnPrimaryBg),
				StrokeWidth: core.AdminButtonStrokeWidth,
				TextSize:    core.AdminDialogBtnFontSize,
				Bold:        true,
				Disabled:    false,
				Align:       fyne.TextAlignCenter, // 👈 居中对齐
				Wrap:        fyne.TextWrapOff,     // 👈 不换行
				Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
				OnTapped: func() {
					if selDialog != nil {
						selDialog.Hide()
					}
					ws.sourceTab = 0
					ws.localBankKeys = checkedKeys
					ws.localQuestions = nil
					// 换库/换源：整体重置选择/配额/确认状态（详见 resetSourceSelection），
					// 防止旧选择"预选"新库同 ID 题目、陈旧配额与确认状态继续通过校验。
					resetSourceSelection(ws)

					var loadErrMsg string
					for _, key := range checkedKeys {
						filePath := fmt.Sprintf("%s/%s.json", storageDir, key)
						data, err := storageRelated.ReadFileWithChecksum(filePath)
						if err != nil {
							// 弹窗前留痕：组卷读取本地题库文件失败属于系统故障，必须落日志。
							slog.Error("failed to read local bank file for exam", "file", filePath, "err", err)
							loadErrMsg = core.AdminReadFileErrMsg + err.Error()
							break
						}
						var bankData parser.BankData
						if err := json.Unmarshal(data, &bankData); err != nil {
							// 弹窗前留痕：组卷解析本地题库文件失败通常意味着文件损坏，必须落日志。
							slog.Error("failed to parse local bank file for exam", "file", filePath, "err", err)
							loadErrMsg = core.AdminParseJSONErrMsg
							break
						}
						if bankData.DisplayName == "" {
							bankData.DisplayName = parser.ExtractFileName(key)
						}
						bankQuestions := convertBankDataToQuestions(&bankData)
						ws.localQuestions = append(ws.localQuestions, bankQuestions...)
					}
					if loadErrMsg != "" {
						customElements.ShowCustomInformation(core.AdminErrorText, loadErrMsg, w)
						// 来源已切换但加载失败：仍重建后续页以呈现重置后的状态，
						// 避免旧页面卡片继续持有旧 selectedQIDs 引用、写入已脱离状态的映射。
						updateSourceSelection(ws, localBtn, serverBtn, w, state)
						return
					}
					// 多本地题库组卷：不同题库的位置性编号（"1"、"2"…）会跨题库碰撞，
					// 先唯一化再进入选择/组卷流程，避免考试快照 ID 重复导致答案串题、
					// 选择状态（selectedQIDs 以 ID 为键）互相污染。
					disambiguateLocalQuestionIDs(ws.localQuestions)
					updateSourceSelection(ws, localBtn, serverBtn, w, state)
				},
			})

			// 取消按钮（标识符：cancelBtn，名称："取消"）：关闭本地题库选择对话框，不执行任何加载操作。
			cancelBtn := customElements.NewButton(customElements.ButtonSpec{
				Text:        core.AdminCancelText,
				Width:       core.DialogActionBtnWidth,
				Height:      core.DialogActionBtnHeight,
				TextColor:   core.HexColor(core.TextBodyColor),
				BgColor:     core.HexColor(core.CardBgColor),
				StrokeColor: core.HexColor(core.BorderLightColor),
				StrokeWidth: core.AdminCancelBtnStrokeWidth,
				TextSize:    core.AdminDialogBtnFontSize,
				Bold:        false,
				Disabled:    false,
				Align:       fyne.TextAlignCenter, // 👈 居中对齐
				Wrap:        fyne.TextWrapOff,     // 👈 不换行
				Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
				OnTapped: func() {
					if selDialog != nil {
						selDialog.Hide()
					}
				},
			})

			btnRow := container.NewHBox(cancelBtn, layout.NewSpacer(), confirmBtn)
			selContent := container.NewVBox(
				selectLabel,
				container.NewGridWrap(fyne.NewSize(1, core.LayoutSpacingH10)),
				container.NewCenter(checkScroll),
				container.NewGridWrap(fyne.NewSize(1, core.LayoutSpacingH15)),
				container.NewCenter(btnRow),
			)

			selDialog = dialog.NewCustomWithoutButtons(core.AdminSelectLocalBankTitle, selContent, w)
			selDialog.Show()
		},
	})

	// 服务器题库按钮（标识符：serverBtn，名称："服务器题库"）：点击后弹出服务器题库选择对话框，从服务器加载题库数据。
	serverBtn = customElements.NewButton(customElements.ButtonSpec{
		Text:        core.AdminServerBankBtnLabel,
		Width:       core.BtnLargeWidth,
		Height:      core.BtnLargeHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnSecondaryBg),
		StrokeColor: core.HexColor(core.BtnSecondaryBg),
		StrokeWidth: core.AdminButtonStrokeWidth,
		TextSize:    core.AdminLocalBtnFontSize,
		Bold:        false,
		Disabled:    false,
		Align:       fyne.TextAlignCenter, // 👈 居中对齐
		Wrap:        fyne.TextWrapOff,     // 👈 不换行
		Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
		OnTapped: func() {
			// 从服务器获取题库列表
			state.FetchServerBankList(func(success bool, banks []network.ServerBankItem, msg string) {
				if !success {
					customElements.ShowCustomInformation(core.AdminErrorText, msg, w)
					return
				}

				if len(banks) == 0 {
					customElements.ShowCustomInformation(core.AdminInfoText, "暂无服务器题库", w)
					return
				}

				selectLabel := widget.NewLabel("请选择服务器题库")
				selectLabel.Wrapping = fyne.TextWrapWord
				selectLabel.TextStyle = fyne.TextStyle{Bold: true}

				var checkObjs []fyne.CanvasObject
				var checkedBankIDs []int
				for _, bank := range banks {
					showName := bank.DisplayName
					cb := widget.NewCheck(showName, func(checked bool) {
						if checked {
							checkedBankIDs = append(checkedBankIDs, bank.BankID)
						} else {
							for j, id := range checkedBankIDs {
								if id == bank.BankID {
									checkedBankIDs = append(checkedBankIDs[:j], checkedBankIDs[j+1:]...)
									break
								}
							}
						}
					})
					checkObjs = append(checkObjs, cb)
				}

				checkVBox := container.NewVBox(checkObjs...)
				checkScroll := container.NewVScroll(checkVBox)
				checkScroll.SetMinSize(fyne.NewSize(core.LocalBankDialogWidth, core.LocalBankDialogHeight))

				var selDialog dialog.Dialog
				// 确认选择按钮（标识符：confirmBtn，名称："确认"）：确认选中的服务器题库并下载题目数据。
				confirmBtn := customElements.NewButton(customElements.ButtonSpec{
					Text:        core.AdminConfirmText,
					Width:       core.DialogActionBtnWidth,
					Height:      core.DialogActionBtnHeight,
					TextColor:   core.HexColor(core.CardBgColor),
					BgColor:     core.HexColor(core.BtnPrimaryBg),
					StrokeColor: core.HexColor(core.BtnPrimaryBg),
					StrokeWidth: core.AdminButtonStrokeWidth,
					TextSize:    core.AdminDialogBtnFontSize,
					Bold:        true,
					Disabled:    false,
					Align:       fyne.TextAlignCenter, // 👈 居中对齐
					Wrap:        fyne.TextWrapOff,     // 👈 不换行
					Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
					OnTapped: func() {
						if selDialog != nil {
							selDialog.Hide()
						}
						ws.sourceTab = 1
						ws.serverBankIDs = checkedBankIDs
						ws.serverQuestions = nil
						// 换库/换源：整体重置选择/配额/确认状态（详见 resetSourceSelection），
						// 防止旧选择"预选"新库同 ID 题目、陈旧配额与确认状态继续通过校验。
						resetSourceSelection(ws)
						// 来源已切换：立即重建后续页（此时参数未确认，选题页显示占位提示），
						// 避免下载期间旧页面卡片继续持有旧 selectedQIDs 引用、写入已脱离状态的映射。
						updateSourceSelection(ws, localBtn, serverBtn, w, state)

						// 下载选中的服务器题库数据
						downloadCount := 0
						totalBanks := len(checkedBankIDs)

						for _, bankID := range checkedBankIDs {
							state.DownloadServerBankForExam(bankID, func(success bool, downloadMsg string, bankData *network.ServerBankData) {
								// 每个下载通过回调拿到自己的数据，不读取共享的当前题库字段：
								// 其他题库的并发下载不会覆盖/陈旧化当前向导的数据源。
								if success && bankData != nil {
									// 将服务器题目数据追加到 ws.serverQuestions
									for _, sq := range bankData.Questions {
										ws.serverQuestions = append(ws.serverQuestions, sq)
									}
								} else {
									customElements.ShowCustomInformation(core.AdminErrorText, "下载题库失败: "+downloadMsg, w)
								}

								downloadCount++
								if downloadCount == totalBanks {
									// 多服务器题库组卷：不同题库的题目 ID 可能跨题库碰撞，
									// 全部下载完成后统一唯一化，再进入选择/组卷流程，
									// 避免考试快照 ID 重复导致答案串题、选择状态互相污染。
									disambiguateServerQuestionIDs(ws.serverQuestions)
									updateSourceSelection(ws, localBtn, serverBtn, w, state)
								}
							})
						}
					},
				})

				// 取消按钮（标识符：cancelBtn，名称："取消"）：关闭服务器题库选择对话框，不执行任何加载操作。
				cancelBtn := customElements.NewButton(customElements.ButtonSpec{
					Text:        core.AdminCancelText,
					Width:       core.DialogActionBtnWidth,
					Height:      core.DialogActionBtnHeight,
					TextColor:   core.HexColor(core.TextBodyColor),
					BgColor:     core.HexColor(core.CardBgColor),
					StrokeColor: core.HexColor(core.BorderLightColor),
					StrokeWidth: core.AdminCancelBtnStrokeWidth,
					TextSize:    core.AdminDialogBtnFontSize,
					Bold:        false,
					Disabled:    false,
					Align:       fyne.TextAlignCenter, // 👈 居中对齐
					Wrap:        fyne.TextWrapOff,     // 👈 不换行
					Truncation:  fyne.TextTruncateOff, // 👈 不换行（截断）
					OnTapped: func() {
						if selDialog != nil {
							selDialog.Hide()
						}
					},
				})

				btnRow := container.NewHBox(cancelBtn, layout.NewSpacer(), confirmBtn)
				selContent := container.NewVBox(
					selectLabel,
					container.NewGridWrap(fyne.NewSize(1, core.LayoutSpacingH10)),
					container.NewCenter(checkScroll),
					container.NewGridWrap(fyne.NewSize(1, core.LayoutSpacingH15)),
					container.NewCenter(btnRow),
				)

				selDialog = dialog.NewCustomWithoutButtons("选择服务器题库", selContent, w)
				selDialog.Show()
			})
		},
	})

	sourceTitle := customElements.CreateLabel(core.AdminSourcePageTitle, core.HexColor(core.TextPrimaryColor), core.FontSizeMedium, true, true)
	sourceHint := canvas.NewText(core.AdminSourceHint, core.HexColor(core.TextSecondaryColor))
	sourceHint.TextSize = core.FontSizeSmall
	sourceHint.Alignment = fyne.TextAlignCenter

	sourceContainer := container.NewVBox(
		sourceTitle,
		container.NewGridWrap(fyne.NewSize(1, 10)),
		sourceHint,
		container.NewGridWrap(fyne.NewSize(1, 20)),
		container.NewHBox(layout.NewSpacer(), localBtn, serverBtn, layout.NewSpacer()),
	)

	return container.NewPadded(container.NewVBox(
		layout.NewSpacer(),
		container.NewCenter(sourceContainer),
		layout.NewSpacer(),
		layout.NewSpacer(),
	))
}

// updateSourceSelection 更新题库来源选择状态并重建向导后续页面。
//
// 功能说明：
// 刷新本地题库和服务器题库按钮的视觉状态，刷新题目列表显示，并按最新状态重建
// 考试参数页、题目选择页、目标用户页与确认推送页。换库/换源后 selectedQIDs/
// typeCounts/examParamsConfirmed 已被 resetSourceSelection 重置，后续页必须整体
// 重建：否则旧页面卡片继续持有旧 selectedQIDs map 的引用（点击写入已脱离状态的
// 映射，选择丢失），陈旧确认状态也会让向导带着旧配额继续。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
//   - localBtn: *customElements.CustomButton，本地题库按钮引用。
//   - serverBtn: *customElements.CustomButton，服务器题库按钮引用。
func updateSourceSelection(ws *AdminExamCreateState, localBtn, serverBtn *customElements.CustomButton, w fyne.Window, state *core.AppState) {
	localBtn.Refresh()
	serverBtn.Refresh()
	refreshQuestionList(ws)
	if ws.wizard == nil {
		return
	}
	if len(ws.wizard.Items) > 1 {
		ws.wizard.Items[1].Content = buildExamParamsPage(ws, w, state)
	}
	if len(ws.wizard.Items) > 2 {
		ws.wizard.Items[2].Content = buildQuestionSelectPage(ws)
	}
	if len(ws.wizard.Items) > 3 {
		ws.wizard.Items[3].Content = buildUserSelectPage(ws, w, state)
	}
	if len(ws.wizard.Items) > 4 {
		ws.wizard.Items[4].Content = buildConfirmPage(ws, w, state)
	}
	ws.wizard.Refresh()
}

// refreshQuestionList 根据题库来源刷新题目列表显示。
//
// 功能说明：
// 根据当前考试参数确认状态、题库来源（本地或服务器），重新渲染并刷新题目列表的UI显示。
//
// 输入参数：
//   - ws: *AdminExamCreateState，管理员考试创建状态对象。
func refreshQuestionList(ws *AdminExamCreateState) {
	if ws.qListVBox == nil {
		return
	}
	ws.qListVBox.Objects = nil
	if !ws.examParamsConfirmed {
		noData := canvas.NewText(core.AdminParamsNotSetMsg, core.HexColor(core.TextMutedColor))
		noData.Alignment = fyne.TextAlignCenter
		noData.TextSize = 30
		ws.qListVBox.Add(noData)
		ws.qListVBox.Refresh()
		return
	}
	if ws.sourceTab == 0 && len(ws.localQuestions) > 0 {
		renderLocalQuestions(ws)
	} else if ws.sourceTab == 1 && len(ws.serverQuestions) > 0 {
		renderServerQuestions(ws)
	} else {
		noData := canvas.NewText(core.AdminNoQuestionsAvailableMsg, core.HexColor(core.TextMutedColor))
		noData.Alignment = fyne.TextAlignCenter
		noData.TextSize = 14
		ws.qListVBox.Add(noData)
	}
	ws.qListVBox.Refresh()
}
