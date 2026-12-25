package managementRelated

import (
	"fmt"
	"fyne.io/fyne/v2"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/network"
	"github.com/gzjjjfree/practice/parser"
	"strconv"
)

// downloadBankForOwner 从所有者列表中下载题库。
//
// 功能说明：
// 弹出确认对话框，用户确认后调用 executeDownloadAndSave 函数执行下载和保存操作。
//
// 参数说明：
//   - w: fyne.Window 类型，表示当前的窗口对象。
//   - state: *core.AppState 类型，表示全局应用状态。
//   - bank: *network.BankItem 类型，题库项。
//   - onBack: func() 类型，操作完成后的回调函数。
//
// 核心业务逻辑：
//
//	提取题库的显示名称（若为空则使用 BankName），调用 customElements.ShowCustomConfirm 弹出确认对话框，用户确认后调用 executeDownloadAndSave 执行下载与保存流程。
func downloadBankForOwner(w fyne.Window, state *core.AppState, bank *network.BankItem, onBack func()) {
	displayName := bank.DisplayName
	if displayName == "" {
		displayName = bank.BankName
	}

	customElements.ShowCustomConfirm(
		core.BankManageConfirmDownloadMsg,
		"确定",
		"取消",
		customElements.NewCenterRichText(fmt.Sprintf(core.BankManageConfirmDownloadConfirmMsg, displayName)),
		func(confirm bool) bool {
			if confirm {
				executeDownloadAndSave(w, state, bank.BankID, displayName, onBack)
			}
			return true
		},
		w,
	)
}

// convertToImportQuestions 将本地题库题目格式转换为导入服务器的题目格式。
//
// 功能说明：
// 遍历本地题库题目列表，将其转换为网络导入所需的题目项格式。
//
// 参数说明：
//   - questions: []parser.QuestionItem 类型，本地题库题目列表。
//
// 返回值：
//   - []network.ImportQuestionItem：转换后的网络导入题目项列表。
//
// 核心业务逻辑：
//
//	遍历输入的 questions 切片，提取每道题的 ID、Type、Content、Answer、Options、Difficulty 字段，
//	构造为 network.ImportQuestionItem 并返回。按规范 3.3.4：题型转换为线格式（英文），
//	多选题答案转换为英文逗号分隔的选项键（如 "A,C"）。导入接口不校验题目内容，
//	内容校验发生在创建考试模板/创建并推送的快照固化阶段（3.4.2/3.4.8）。
func convertToImportQuestions(questions []parser.QuestionItem) []network.ImportQuestionItem {
	var result []network.ImportQuestionItem
	for i, q := range questions {
		// 服务器导入接口要求 questions[].id 为 int（规范 3.3.4）；本地 UUID 形态的
		// 稳定 ID 无法数字化，回退为位置序号，保证导入请求始终合法。
		idInt, err := strconv.Atoi(q.ID)
		if err != nil {
			idInt = i + 1
		}
		result = append(result, network.ImportQuestionItem{
			ID:         idInt,
			Type:       wireQuestionType(q.Type),
			Content:    q.Content,
			Answer:     wireAnswer(q.Type, q.Answer),
			Options:    q.Options,
			Difficulty: q.Difficulty,
		})
	}
	return result
}
