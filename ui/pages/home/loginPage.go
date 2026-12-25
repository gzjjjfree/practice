package home

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	"github.com/gzjjjfree/practice/core"
	"github.com/gzjjjfree/practice/customElements"
)

// ShowLoginPage 渲染用户登录页面。
func ShowLoginPage(w fyne.Window, state *core.AppState, backToHome func()) {
	// Page background
	pageBg := canvas.NewRectangle(core.HexColor(core.PageBgColor))

	// Card background
	cardBg := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	cardBg.CornerRadius = core.LargeCardCorner
	cardBg.StrokeColor = core.HexColor(core.BorderLightColor)
	cardBg.StrokeWidth = core.StrokeThin

	// 密码框与登录按钮之间增加占位隔离 (24px)
	btnGap := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	btnGap.SetMinSize(fyne.NewSize(1, 24))

	// Title with icon
	titleText := customElements.CreateLabel("🔐 用户登录", core.HexColor(core.TextPrimaryColor), core.FontSizeTitle, true, true)
	subtitleText := customElements.CreateLabel("请登录以使用全部功能", core.HexColor(core.TextSecondaryColor), core.FontSizeSubtitle, false, true)

	// Username input group
	// 用户名标签：左侧增加内边距（例如 10 像素）
	usernameLabel := customElements.CreateLabel("用户名", core.HexColor(core.TextSecondaryColor), core.FontSizeSmall, false, false)
	paddedUsernameLabel := container.New(
		layout.NewCustomPaddedLayout(0, 0, 10, 0), // 参数依次为：上, 下, 左, 右
		usernameLabel,
	)

	usernameInput := widget.NewEntry()
	usernameInput.SetPlaceHolder("请输入用户名")

	// 用户名输入框：右侧增加内边距（例如 10 像素）
	paddedUsernameInput := container.New(
		layout.NewCustomPaddedLayout(0, 0, 0, 10), // 右侧设为 10 像素
		usernameInput,
	)

	// Password input group
	passwordLabel := customElements.CreateLabel("密码", core.HexColor(core.TextSecondaryColor), core.FontSizeSmall, false, false)
	paddedPasswordLabel := container.New(
		layout.NewCustomPaddedLayout(0, 0, 10, 0), // 参数依次为：上, 下, 左, 右
		passwordLabel,
	)

	passwordInput := widget.NewPasswordEntry()
	passwordInput.SetPlaceHolder("请输入密码")

	paddedPasswordInput := container.New(
		layout.NewCustomPaddedLayout(0, 0, 0, 10), // 右侧设为 10 像素
		passwordInput,
	)

	// 记住用户名复选框（S1：不再明文持久化密码；自动登录仅回填用户名）
	rememberCheck := widget.NewCheck("记住用户名", nil)
	prefs := fyne.CurrentApp().Preferences()
	rememberMe := prefs.Bool("RememberLogin")
	if rememberMe {
		rememberCheck.SetChecked(true)
		usernameInput.SetText(prefs.String("SavedUsername"))
	}
	// 清除历史版本可能残留的明文密码（该 fyne 版本无 RemoveKey，以空串覆写清除）
	if prefs.String("SavedPassword") != "" {
		prefs.SetString("SavedPassword", "")
	}

	// 登录按钮
	var loginBtn *customElements.CustomButton

	// Unified login action to satisfy DRY principle
	onLoginSubmit := func() {
		username := strings.TrimSpace(usernameInput.Text)
		password := passwordInput.Text

		if username == "" || password == "" {
			customElements.ShowCustomInformation("提示", "请输入用户名和密码", w)
			return
		}

		// 保存或清除偏好设置（仅记住用户名；不持久化密码）
		if rememberCheck.Checked {
			prefs.SetBool("RememberLogin", true)
			prefs.SetString("SavedUsername", username)
		} else {
			prefs.SetBool("RememberLogin", false)
			prefs.SetString("SavedUsername", "")
		}
		// 清除历史版本可能残留的明文密码（该 fyne 版本无 RemoveKey，以空串覆写清除）
		if prefs.String("SavedPassword") != "" {
			prefs.SetString("SavedPassword", "")
		}

		// 禁用登录按钮，防止因网络延迟导致的连续点击，并给予用户清晰的已点击视觉反馈
		if loginBtn != nil {
			loginBtn.Disable()
		}

		go func() {
			handleLogin(
				state,
				usernameInput,
				passwordInput,
				func() {
					fyne.Do(func() {
						// 登录成功，启用按钮（虽然会跳转，但为了完整性）
						if loginBtn != nil {
							loginBtn.Enable()
						}
					})
				},
				func(msg string) {
					fyne.Do(func() {
						// 登录失败，启用按钮
						if loginBtn != nil {
							loginBtn.Enable()
						}
						customElements.ShowCustomInformation("登录失败", msg, w)
					})
				},
				func() {
					fyne.Do(func() {
						backToHome()
					})
				},
			)
		}()
	}

	// Pressing Enter on Username shifts focus to Password; Pressing Enter on Password triggers Login
	usernameInput.OnSubmitted = func(_ string) {
		if canvasRef := w.Canvas(); canvasRef != nil {
			canvasRef.Focus(passwordInput)
		}
	}
	passwordInput.OnSubmitted = func(_ string) {
		onLoginSubmit()
	}

	loginBtn = customElements.NewButton(customElements.ButtonSpec{
		Text:        "登    录",
		Width:       core.DefaultBtnWidth,
		Height:      core.DefaultBtnHeight,
		TextColor:   core.HexColor(core.CardBgColor),
		BgColor:     core.HexColor(core.BtnPrimaryBg),
		StrokeColor: core.HexColor(core.BtnPrimaryBg),
		StrokeWidth: core.StrokeMedium,
		TextSize:    core.FontSizeHeading,
		Bold:        true,
		Disabled:    false,
		Align:       fyne.TextAlignCenter,
		Wrap:        fyne.TextWrapOff,
		Truncation:  fyne.TextTruncateOff,
		OnTapped:    onLoginSubmit,
	})
	// 1. 在 FormLayout 中加入透明占位块，拉开“用户名”与“密码”的上下行距 (18px)
	spacerLeft := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	spacerLeft.SetMinSize(fyne.NewSize(1, 18))
	spacerRight := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	spacerRight.SetMinSize(fyne.NewSize(1, 18))

	formInputs := container.New(layout.NewFormLayout(),
		paddedUsernameLabel, paddedUsernameInput,
		spacerLeft, spacerRight, // 👈 占位拉开两行输入框间距
		paddedPasswordLabel, paddedPasswordInput,
	)

	btnContainer := container.NewCenter(
		container.NewGridWrap(fyne.NewSize(core.DefaultBtnWidth, core.DefaultBtnHeight), loginBtn),
	)

	formVBox := container.NewVBox(
		formInputs,
		btnGap,
		rememberCheck,
		btnGap,
		btnContainer,
		btnGap,
	)

	// 标题与副标题之间间隔 (8px)
	titleGap := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	titleGap.SetMinSize(fyne.NewSize(1, 8))

	headerVBox := container.NewVBox(
		btnGap,
		titleText,
		titleGap,
		subtitleText,
	)

	// 头部与表单部分之间间隔 (20px)
	headerFormGap := canvas.NewRectangle(core.HexColor(core.CardBgColor))
	headerFormGap.SetMinSize(fyne.NewSize(1, 20))

	cardInner := container.NewVBox(
		headerVBox,
		headerFormGap,
		formVBox,
	)

	// Card content — 内边距包裹
	cardContent := container.NewPadded(cardInner)
	cardStack := container.NewStack(cardBg, cardContent)

	// 响应式宽度卡片（最大 380px，左右各保留至少 20px 边距）
	responsiveCard := container.New(&ResponsiveWidthLayout{MaxWidth: 380, Margin: 10}, cardStack)

	// =================【重点：使用 1:2 空间比例锁定 1/3 位置】=================
	topOneThirdContainer := container.New(
		layout.NewVBoxLayout(),
		layout.NewSpacer(), // 上方占 1 份空间
		responsiveCard,     // 登录卡片（自适应宽度，置于上方 1/3 处）
		layout.NewSpacer(), // 下方占 2 份空间（2 个 Spacer 叠加）
		layout.NewSpacer(),
	)

	title := customElements.GetTitle()

	// Main layout
	mainContent := container.NewBorder(
		title,
		nil,
		nil,
		nil,
		topOneThirdContainer, // 👈 插入 1/3 位置容器
	)

	mainLayout := container.NewStack(pageBg, mainContent)

	w.SetContent(mainLayout)
}

// handleLogin 执行用户登录操作。
// 空用户名/密码已由调用方 onLoginSubmit 在进入本函数前校验并拦截，
// 此处不再重复校验（原分支在正常流程下不可达）。
func handleLogin(state *core.AppState, usernameInput *widget.Entry, passwordInput *widget.Entry, onSuccess func(), onFailed func(string), backToHome func()) {
	username := strings.TrimSpace(usernameInput.Text)
	password := passwordInput.Text

	state.Login(username, password, func(success bool, msg string) {
		if success {
			onSuccess()
			backToHome()
		} else {
			onFailed(msg)
		}
	})
}

// ResponsiveWidthLayout 实现响应式宽度布局，模拟 max-width 并保证左右边距
type ResponsiveWidthLayout struct {
	MaxWidth float32
	Margin   float32
}

func (l *ResponsiveWidthLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}
	obj := objects[0]
	w := size.Width - (l.Margin * 2)
	if w > l.MaxWidth {
		w = l.MaxWidth
	}
	if w < 100 {
		w = 100
	}
	minSize := obj.MinSize()
	obj.Resize(fyne.NewSize(w, minSize.Height))
	x := (size.Width - w) / 2
	obj.Move(fyne.NewPos(x, 0))
}

func (l *ResponsiveWidthLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if len(objects) == 0 {
		return fyne.NewSize(0, 0)
	}
	minSize := objects[0].MinSize()
	return fyne.NewSize(l.MaxWidth+l.Margin*2, minSize.Height)
}
