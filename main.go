package main

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"

	"github.com/gzjjjfree/practice/androidutil"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
	"github.com/gzjjjfree/practice/gz_theme"
	storagerelated "github.com/gzjjjfree/practice/storageRelated"
	"github.com/gzjjjfree/practice/ui/pages/home"
)

// Compile-time check: ForcedDarkTheme implements fyne.Theme.
//var _ fyne.Theme = (*gz_theme.ForcedDarkTheme)(nil)

// main 程序入口，初始化应用并启动首页。
func main() {
	a := app.NewWithID("com.gzjjjfree.practice")

	a.Lifecycle().SetOnStarted(func() {
		go func() {
			androidutil.SetLightSystemBars()
			time.Sleep(time.Second) // 启动时序竞争，延迟补一次
			androidutil.SetLightSystemBars()
		}()
	})
	a.Lifecycle().SetOnEnteredForeground(func() {
		androidutil.SetLightSystemBars() // 旋转/配置变化后 fyne 会重置，进前台兜底
	})

	// 设置自定义存储目录（用于测试或特殊需求）
	// storage.SetStorageDir("/path/to/custom/storage")

	a.Settings().SetTheme(&gz_theme.ForcedDarkTheme{})

	w := a.NewWindow("题库练习系统")
	w.Resize(fyne.NewSize(400, 750))

	// 应用退出前冲刷待执行的防抖保存：答题进度经 500ms 防抖异步落盘，若退出前
	// 500ms 内有作答且未冲刷，这部分进度会丢失。窗口关闭（桌面端退出）时同步
	// 等待所有待保存任务完成。
	w.SetOnClosed(func() {
		storagerelated.FlushPendingSaves()
	})
	// Android 端进程可能被直接杀死而不触发窗口关闭事件；应用进入后台时尽力冲刷一次，
	// 作为退出前落盘的兜底。
	a.Lifecycle().SetOnStopped(func() {
		storagerelated.FlushPendingSaves()
	})

	state := core.NewAppState()
	state.SetWindow(w)

	// 将 core 包的错误弹窗函数接线到项目自定义对话框实现：
	// 服务器业务错误（code != 0）经 HandleAPIError → handleServerErrorCode 由此弹窗提示用户。
	// 注意：若未接线，core.handleServerErrorCode 会返回 false 并回退到 failCallback，
	// 确保业务错误绝不会被静默吞掉。
	core.SetShowCustomConfirm(func(title, message string, _ func(bool), parent fyne.Window) {
		customElements.ShowCustomInformation(title, message, parent)
	})

	// 扫描本地已有的缓存 json 文件充当 "StoredFiles"
	storagerelated.RefreshLocalFilesList(state)

	// Initialize network layer (loads saved token if exists)
	state.InitNetwork()

	// ==================== 启动时自动加载上次题库 ====================
	lastBankKey := a.Preferences().String("LastOpenedBankKey")
	if lastBankKey != "" {
		storagerelated.LoadAndRenderBank(w, state, lastBankKey)
	}
	// ================================================================

	// 启动时先显示登录界面，登录成功后才进入主界面
	home.ShowLoginPage(w, state, func() {
		home.ShowHome(w, state)
	})

	w.ShowAndRun()
}
