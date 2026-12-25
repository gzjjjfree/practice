package core

// ==================== 全局配置与业务时间参数 ====================
// 将所有硬编码的阈值、延迟时间、尺寸抽为常量，方便统一调优。

// --- 手势滑动 ---
const (
	SwipeThreshold = float32(40.0) // 横向滑动触发翻页的最小累积位移阈值
)

// --- 响应式布局与屏幕断点常量 ---
const (
	DefaultCanvasWidth   = float32(400)  // 默认画布宽度
	DefaultCanvasHeight  = float32(750)  // 默认画布高度
	SmallScreenWidth     = float32(550)  // 小屏幕宽度阈值
	SmallScreenHeight    = float32(700)  // 小屏幕高度阈值
	TabletWidth          = float32(768)  // 平板设备宽度阈值
	DesktopWidth         = float32(1024) // 大屏/桌面设备宽度阈值
	MinResponsiveWidth   = float32(100)  // 响应式最小内容宽度
	DialogMaxHeightRatio = 0.75          // 对话框最大高度占画布比例
)

// --- 自动跳转延迟 ---
const (
	SingleCorrectDelay = 350 // 单选/判断题答对后自动跳下一题的延迟（毫秒）
	MultiCorrectDelay  = 500 // 多选题答对后自动跳下一题的延迟（毫秒）
)

// --- 搜索防抖 ---
const (
	SearchDebounceMs = 300 // 搜索输入框防抖延迟（毫秒）
)

// ==================== UI 尺寸与间距常量 (Dimensions & Spacing) ====================

// --- 圆角半径 (Corner Radii) ---
const (
	CardCornerRadius         = float32(8)  // 标准卡片圆角半径
	LargeCardCorner          = float32(12) // 大尺寸容器（如登录页、弹窗）圆角半径
	InputCornerRadius        = float32(6)  // 输入框圆角半径
	SmallButtonCorner        = float32(4)  // 小按钮/基础组件圆角半径
	TemplateCardCornerRadius = float32(8)  // 模板卡片圆角半径
	AnswerRevealCornerRadius = float32(6)  // 答案展开卡片圆角半径
)

// --- 尺寸与宽高 (Widths & Heights) ---
const (
	OptionSpacing       = float32(2)   // 选项之间的垂直间距
	ActionBtnWidth      = float32(120) // 操作类按钮宽度 (如开始考试, 查看详情)
	ActionBtnHeight     = float32(35)  // 底部操作按钮标准高度
	FileListItemHeight  = float32(35)  // 首页文件列表单项高度
	MaxFileListHeight   = float32(300) // 首页文件列表最大生长高度
	BottomPaddingHeight = float32(15)  // 底部安全垫片高度
	PageMarginHeight    = float32(12)  // 页面边距高度
	IconFixedBoxSize    = float32(24)  // 选项右侧图标固定盒子尺寸

	DialogMinWidth        = float32(300) // 对话框最小宽度
	DialogButtonGap       = float32(40)  // 对话框按钮间的水平间距
	DialogVerticalGap     = float32(20)  // 对话框内部垂直间距
	DialogActionBtnWidth  = float32(100) // 对话框操作按钮宽度
	DialogActionBtnHeight = float32(35)  // 对话框操作按钮高度

	AdminExamWizardHeight  = float32(500) // 向导滚动区域最小高度
	FilterItemHeight       = float32(15)  // 筛选页面列表项高度
	ListWrapHeight         = float32(8)   // 通用列表包装高度
	CreatePushBtnWidth     = float32(200) // 创建并推送按钮宽度
	CreatePushBtnHeight    = float32(45)  // 创建并推送按钮高度
	AdminUserListHeight    = float32(300) // 用户选择页滚动区域最小高度
	AdminSummarySpacingH20 = float32(20)  // 确认页面摘要间距高度
	AdminListSpacingH8     = float32(8)   // 列表项间距高度
	AdminListSpacingH20    = float32(20)  // 分割线/容器间距高度
	AdminListSpacingH30    = float32(30)  // 大间距高度

	LocalBankDialogWidth       = float32(300) // 本地题库选择对话框宽度
	LocalBankDialogHeight      = float32(200) // 本地题库选择对话框高度
	ExamParamsConfirmBtnWidth  = float32(110) // 考试参数确认按钮宽度
	ExamParamsConfirmBtnHeight = float32(32)  // 考试参数确认按钮高度
	TypeEntryBoxSizeW          = float32(60)  // 题型数量输入框宽度
	TypeEntryBoxSizeH          = float32(36)  // 题型数量输入框高度
	TypeCardGridWrapWidth      = float32(135) // 题型卡片网格包装宽度
	TypeCardGridWrapHeight     = float32(40)  // 题型卡片网格包装高度

	DefaultBtnWidth   = float32(220) // 默认按钮宽度
	DefaultBtnHeight  = float32(48)  // 默认按钮高度
	BackBtnWidth      = float32(90)  // 返回按钮宽度
	BtnAutoSizeWidth  = float32(0)   // 自适应按钮宽度（为0表示自适应）
	BtnAutoSizeHeight = float32(35)  // 自适应按钮高度（为0表示自适应）
	BackBtnHeight     = float32(35)  // 返回按钮高度
	NavButtonWidth    = float32(100) // 导航/操作类按钮宽度 (如上一题、下一题、提交)
	NavButtonHeight   = float32(35)  // 导航/操作类按钮高度

	ModalGridItemSize   = float32(50)  // 题目导航弹窗网格项尺寸
	ModalCloseBtnWidth  = float32(120) // 弹窗关闭按钮宽度
	ModalCloseBtnHeight = float32(36)  // 弹窗关闭按钮高度

	CardActionBtnWidth            = float32(80)  // 卡片操作按钮（编辑/删除）宽度
	UserManageDialogWidth         = float32(380) // 用户管理对话框宽度
	UserManageDialogHeight        = float32(240) // 用户管理对话框高度
	UserManageScrollMinHeight     = float32(400) // 用户/管理员列表滚动区域最小高度
	MyExamsScrollMinHeight        = float32(400) // 我的考试列表滚动区域最小高度
	BankManageCardBtnWidth        = float32(80)  // 题库管理卡片操作按钮宽度
	TemplateEditBtnWidth          = float32(80)  // 编辑按钮宽度
	TemplateCancelExamBtnWidth    = float32(100) // 取消考试按钮宽度
	TemplateExportResultsBtnWidth = float32(100) // 导出结果按钮宽度
	TemplateDeleteBtnWidth        = float32(80)  // 删除按钮宽度
	TemplateBtnHeight             = float32(35)  // 模板操作按钮高度

	StarBtnSize      = float32(24) // 收藏星标按钮尺寸
	StatsRowGapWidth = float32(35) // 底部统计信息 gap 宽度
	StatsRowHeight   = float32(35) // 底部统计行高度

	BtnLargeWidth       = float32(120) // 大型操作按钮宽度
	BtnLargeHeight      = float32(40)  // 大型操作按钮高度
	BtnMediumWideWidth  = float32(180) // 中等宽按钮宽度
	BtnMediumWideHeight = float32(35)  // 中等宽按钮高度
	BtnSmallWidth       = float32(45)  // 小型辅助按钮宽度
	BtnSmallHeight      = float32(24)  // 小型辅助按钮高度
)

// --- 间距定义 (Spacing) ---
const (
	SpacingSmall      = float32(8)  // 小间距 (如列表项内边距)
	SpacingMedium     = float32(18) // 中等间距 (如输入框上下间距)
	SpacingLarge      = float32(30) // 大间距
	SpacingExtraSmall = float32(10) // 极小间距

	LayoutSpacingH4  = float32(4)  // 布局间隔高度 (GridWrap使用)
	LayoutSpacingH5  = float32(5)  // 布局间隔高度 (GridWrap使用)
	LayoutSpacingH8  = float32(8)  // 布局间隔高度 (GridWrap使用)
	LayoutSpacingH10 = float32(10) // 布局间隔高度 (GridWrap使用)
	LayoutSpacingH15 = float32(15) // 布局间隔高度 (GridWrap使用)
	LayoutSpacingH20 = float32(20) // 布局间隔高度 (GridWrap使用)
	LayoutSpacingH30 = float32(30) // 布局间隔高度 (GridWrap使用)
)

// --- 边框粗细 (Strokes) ---
const (
	StrokeThin                  = float32(1.0) // 薄边框
	StrokeMedium                = float32(1.5) // 中等粗细边框
	AdminButtonStrokeWidth      = float32(1.0) // 标准操作按钮边框宽度
	AdminCancelBtnStrokeWidth   = float32(1.5) // 取消/次要操作按钮边框宽度
	ConfirmParamsBtnStrokeWidth = float32(1.5) // 考试参数确认按钮边框宽度
	CreatePushBtnStrokeWidth    = float32(1.5) // 创建并推送按钮边框宽度
	AnswerRevealStrokeWidth     = float32(2.0) // 答案展开卡片边框宽度
)

// ==================== 字体大小常量 (Typography) ====================
const (
	FontSizeTitle     = float32(26) // 大标题 (如登录页标题)
	FontSizePageTitle = float32(20) // 页面主标题
	FontSizeHeading   = float32(22) // 页面头部/主要标题
	FontSizeBody      = float32(18) // 正文文字 / 列表项文字
	FontSizeSmallest  = float32(13) // 极小文字
	FontSizeSmall     = float32(15) // 小字 (如输入框标签)
	FontSizeMedium    = float32(18) // 中等文字
	FontSizeSubtitle  = float32(14) // 副标题/辅助信息
	FontSizeButton    = float32(18) // 按钮文字大小
	FontSizeDialogMsg = float32(16) // 对话框消息文字大小
	CardNameTextSize  = float32(16) // 卡片名称文字大小

	AdminHeaderFontSize       = float32(15) // 管理员界面标题字体大小 (如分组标题)
	AdminAnsHintFontSize      = float32(13) // 答案提示文字大小
	AdminConfirmTitleFontSize = float32(18) // 确认页面标题字体大小
	AdminSummaryTextSize      = float32(15) // 确认页面摘要文字大小
	AdminInfoTextSize         = float32(14) // 信息提示文字大小

	AdminDialogBtnFontSize   = float32(16) // 对话框按钮字体大小
	AdminConfirmBtnFontSize  = float32(14) // 参数确认按钮字体大小
	AdminLocalBtnFontSize    = float32(18) // 本地题库选择对话框按钮字体大小
	ConfirmParamsBtnFontSize = float32(14) // 考试参数确认按钮字体大小
	CreatePushBtnFontSize    = float32(18) // 创建并推送按钮字体大小
	CardActionBtnFontSize    = float32(14) // 卡片操作按钮字体大小

	TemplateStatusBadgeFontSize = float32(13) // 状态徽章字体大小
	TemplateInfoTextFontSize    = float32(13) // 信息文本字体大小
	TemplateTimeTextFontSize    = float32(12) // 时间信息字体大小
	TemplateTypeLabelFontSize   = float32(14) // 类型标签字体大小
	TemplateEditTitleFontSize   = float32(15) // 编辑对话框标题字体大小

	RightIconTextFontSize  = float32(16) // 选项右侧图标文字大小
	ExamTitleLabelFontSize = float32(16) // 考试题目页面标题字体大小
)

// ==================== 主题颜色常量 (Theme Colors) ====================

// --- 页面与背景色 ---
const (
	PageBgColor     = "#f0f2f5" // 页面整体背景
	SectionBgColor  = "#f7f7f7" // 分区/底部栏背景
	CardBgColor     = "#ffffff" // 卡片、列表项背景
	InputBgColor    = "#ffffff" // 输入框背景
	OptionDefaultBg = "#f9f9f9" // 选项默认背景
	AnswerRevealBg  = "#e6f7ff" // 答案展开背景
)

// --- 边框颜色 ---
const (
	BorderLightColor  = "#e8e8e8" // 轻边框
	BorderMediumColor = "#dddddd" // 中等边框
)

// --- 文字颜色 ---
const (
	TextPrimaryColor   = "#111111" // 主要文字（标题）
	TextBodyColor      = "#222222" // 正文文字
	TextSecondaryColor = "#333333" // 次要文字
	TextHintColor      = "#555555" // 提示文字
	TextMutedColor     = "#666666" // 弱化文字
)

// --- 按钮颜色 ---
const (
	BtnPrimaryBg      = "#418BEC" // 主按钮背景（蓝色）
	BtnSecondaryBg    = "#5D5D5D" // 次要按钮背景（灰色）
	BtnDisabledBg     = "#979595" // 禁用按钮背景
	BtnDisabledStroke = "#eeeeee" // 禁用按钮边框
	BtnSuccessBg      = "#4CAF50" // 成功/应用按钮背景（绿）
	BtnSuccessStroke  = "#4CAF50" // 成功/应用按钮边框
	ColorPushBtnBg    = "#FF8F00" // 推送操作颜色（橙）
	ColorDeleteBtnBg  = "#BB4D4C" // 删除/覆盖操作颜色（红）
)

// --- 状态与反馈颜色 ---
const (
	ColorCorrectBg      = "#E8F5E8" // 正确背景（绿）
	ColorCorrectBorder  = "#06a050" // 正确边框（深绿）
	ColorWrongBg        = "#FFEBEE" // 错误背景（红）
	ColorWrongBorder    = "#ff4d4f" // 错误边框（红）
	ColorWarningBg      = "#FF9800" // 警告/操作颜色（橙）
	ColorWarningBorder  = "#FF9800" // 警告/操作颜色（橙）
	ColorErrorBg        = "#FF6B6B" // 错误背景（红）
	ColorErrorBorder    = "#FF6B6B" // 错误边框（红）
	ColorSelectedBg     = "#e6f7ff" // 选中背景（浅蓝）
	ColorSelectedBorder = "#1890ff" // 选中边框（深蓝）

	StarColor         = "#999999" // 收藏星标颜色
	SearchHighlightBg = "#5aeb55" // 搜索结果高亮绿

	RoleAdminColor      = "#9C27B0" // Admin角色颜色（紫色）
	RoleSuperAdminColor = "#FF6B6B" // Superadmin角色颜色（红色/粉色）

	TemplateStatusDraftColor   = TextHintColor    // 草稿状态颜色
	TemplateStatusActiveColor  = BtnPrimaryBg     // 进行中状态颜色
	TemplateStatusExpiredColor = ColorWrongBorder // 已过期状态颜色
)

// ==================== 题库管理相关常量 ====================

// --- 题目类型与难度 ---
const (
	QTypeSingleChoice = "单选题"
	QTypeMultiChoice  = "多选题"
	QTypeJudge        = "判断题"
	QTypeFillIn       = "填空题"
	QTypeEssay        = "问答题"

	DiffAll    = "全部"
	DiffEasy   = "简单"
	DiffMedium = "中等"
	DiffHard   = "困难"

	BankFilePrefixXlsx    = "xlsxData_"
	BankFilePrefixXls     = "xlsData_"
	BankFilePrefixTxt     = "txtData_"
	BankFilePrefixTxts    = "txtsData_"
	BankFilePrefixJson    = "jsonData_"
	BankExcludeSubstring1 = "错题"
	BankExcludeSubstring2 = "收藏"
	BankExcludeSubstring3 = "答题记录"
)

// --- 按钮文本 ---
const (
	BankManageBackBtnText          = "← 返回"
	BankManageTitleText            = "📚 题库管理"
	BankManageUploadBtnText        = "📤 上传"
	BankManageViewBtnText          = "📋 查看"
	BankManageConfirmUploadBtnText = "确认上传"
	BankManageCancelBtnText        = "取消"
	BankManageConfirmBtnText       = "确认"
	BankManageDownloadBtnText      = "下载"
	BankManagePushBtnText          = "推送"
	BankManageDeleteBtnText        = "删除"
	BankManageOverwriteBtnText     = "覆盖"
	BankManageNewBtnText           = "新增"
)

// --- 对话框标题 ---
const (
	BankManageUploadDialogTitle      = "上传题库"
	BankManageSelectAdminDialogTitle = "选择管理员"
	BankManagePushBankDialogTitle    = "推送题库"
	BankManageFileExistsDialogTitle  = "文件已存在"
)

// --- 提示信息 ---
const (
	BankManageNoLocalBankFilesMsg        = "暂无本地题库文件"
	BankManagePleaseSelectBanksMsg       = "请至少选择一个题库"
	BankManageDuplicateBanksFoundMsg     = "发现重复题库"
	BankManageDuplicateBanksConfirmMsg   = "以下题库已存在，是否覆盖？\n\n%s"
	BankManageUploadCompleteMsg          = "上传完成：成功 %d 个，失败 %d 个"
	BankManageReadLocalFilesErrMsg       = "读取本地文件失败"
	BankManageReadFileErrMsg             = "读取文件失败: %v"
	BankManageParseFileErrMsg            = "解析文件失败: %v"
	BankManagePleaseSelectAdminMsg       = "请选择一个管理员账号"
	BankManageNoBanksMsg                 = "暂无题库"
	BankManageNoMyBanksMsg               = "暂无我的题库"
	BankManageConfirmDeleteMsg           = "确认删除"
	BankManageConfirmDeleteConfirmMsg    = "确定要删除题库【%s】吗？"
	BankManageDeleteSuccessMsg           = "题库已删除"
	BankManagePleaseSelectTargetUsersMsg = "请至少选择一个目标用户"
	BankManagePushSuccessMsg             = "推送成功！推送: %d 个，更新: %d 个"
	BankManagePushConflictMsg            = "冲突: %v"
	BankManageOverwriteTargetBanksMsg    = "如果目标用户已有同名题库，是否覆盖"
	BankManageLocalFileExistsMsg         = "本地已存在名为【%s】的题库。\n\n请选择接下来的操作："
	BankManageConfirmDownloadMsg         = "确认下载"
	BankManageConfirmDownloadConfirmMsg  = "确定要下载题库【%s】吗？"
	BankManageDownloadSuccessMsg         = "题库下载成功"
)

// --- 选择提示 ---
const (
	BankManageSelectUploadBanksMsg = "选择要上传的题库："
	BankManageSelectAdminMsg       = "选择要查看的管理员："
)

// --- 状态文本 ---
const (
	BankManageLoadingText        = "加载中..."
	BankManageErrorTextPrefix    = "错误: "
	BankManageSuccessMsgType     = "成功"
	BankManageErrorMsgType       = "错误"
	BankManageInfoMsgType        = "提示"
	BankManageLoadingTextMsg     = "加载中..."
	BankManageErrorTextPrefixMsg = "错误: "
	BankManageNoMyBanksMsgText   = "暂无我的题库"
)

// --- 格式模板 ---
const (
	BankManageTitleBankOfUserFormat = "📚 %s 的题库"
	BankManageInfoOwnerStatusFormat = "归属: %s | 状态: %s"
	BankManageInfoCreatorTimeFormat = "创建者: %s | 创建时间: %s"
	BankManageNoAdminsToPushMsg     = "没有其他管理员可推送"
	BankManageCheckboxPrefixBank    = "📚 "
	BankManageCheckboxPrefixUser    = "👤 "
	BankManageSubCheckboxPrefixUser = "    └ 👤 "
	BankManageToggleIconDown        = "▶"
	BankManageToggleIconUp          = "▼"
	BankManageToggleIconDisabled    = "  "
)

// ==================== 管理考试/创建考试相关常量 ====================
const (
	AdminBackBtnText               = "← 返回"
	AdminExamCreateTitle           = "📋 推送考试"
	AdminTabSource                 = "题库来源"
	AdminTabExamParams             = "考试设置"
	AdminTabSelect                 = "选择题目"
	AdminTabUser                   = "目标用户"
	AdminTabConfirm                = "确认推送"
	AdminTabTemplates              = "考试列表"
	AdminSourcePageTitle           = "选择题库来源"
	AdminSourceHint                = "从本地题库或服务器题库中选题"
	AdminLocalBankBtnLabel         = "📁 本地题库"
	AdminServerBankBtnLabel        = "🌐 服务器题库"
	AdminSelectLocalBankTitle      = "选择本地题库"
	AdminSelectLocalBankMsg        = "请选择本地题库（可多选）："
	AdminNoLocalBankMsg            = "暂无本地题库"
	AdminConfirmText               = "确定"
	AdminCancelText                = "取消"
	AdminFilterPageTitle           = "筛选条件"
	AdminTypeLabel                 = "题型:"
	AdminDiffLabel                 = "难度:"
	AdminTemplateBtnText           = "📄 从模板快速设置"
	AdminTypeEntryPlaceholder      = "0"
	AdminTemplateDialogTitle       = "选择考试模板"
	AdminTemplateSelectMsg         = "请选择模板（点击选择后自动填充考试参数）："
	AdminApplyTemplateBtn          = "应用模板"
	AdminExamParamsNamePlaceholder = "请输入考试名称"
	AdminExamParamsNameLabel       = "考试名称:"
	AdminExamDurationPlaceholder   = "分钟（如：120）"
	AdminExamDurationLabel         = "考试时长:"
	AdminStartTimeLabel            = "开始时间:"
	AdminEndTimeLabel              = "结束时间:"
	AdminTimeEditBtnText           = "修改"
	AdminConfirmParamsBtnText      = "确认设置"
	AdminNoQuestionsSelectedMsg    = "请先完成选择题目"
	AdminNoFilteredQuestionsMsg    = "没有符合筛选条件的题目"
	AdminParamsNotSetMsg           = "请先完成考试设置"
	AdminSourceNotSetMsg           = "请先完成题库来源"
	AdminUsersNotSetdMsg           = "请先完成用户选择"
	AdminTemplateSelectPrompt      = "请选择模板（点击选择后自动填充考试参数）："
	AdminSuccessSetConfirmed       = "✅ 考试设置已确认成功"

	AdminTypeSettingsTitle          = "各题型数量设置:"
	AdminNoUsersAvailableMsg        = "暂无可选用户"
	AdminCreatePushBtnText          = "✅ 创建并推送考试"
	AdminNoQuestionsAvailableMsg    = "暂无题目可选题"
	AdminNoTemplatesMsg             = "暂无模板"
	AdminConfirmPushTitle           = "确认推送"
	AdminUserSelectionTitleTemplate = "选择目标用户（已选 %d 人）"
	AdminLoadingText                = "加载中..."
	AdminExamNameSummaryTemplate    = "考试名称: %s"
	AdminTimeRangeSummaryTemplate   = "🕒 考试时间：%s 至 %s"

	AdminSummaryNameTemplate          = "考试名称: %s"
	AdminSummaryQuestionCountTemplate = "题目数量: %d"
	AdminSummaryTimeTemplate          = "考试时间: %d 分钟"
	AdminSummaryUserCountTemplate     = "目标用户: %d 人"

	IconSelectedCircle   = "●"
	IconUnselectedCircle = "○"
	IconUserPrefix       = "👤 "
	IconSubUserPrefix    = "    └ 👤 "
	IconAdminPrefix      = "👑 "
	AdminToggleIconDown  = "▶"
	AdminToggleIconUp    = "▼"

	AdminErrorText                    = "错误"
	AdminSuccessText                  = "成功"
	AdminInfoText                     = "提示"
	AdminReadFileErrMsg               = "读取文件失败: "
	AdminParseJSONErrMsg              = "解析数据失败"
	AdminNameRequiredErr              = "请输入考试名称"
	AdminDurationInvalidErr           = "请输入有效的考试时长"
	AdminDurationOutOfRangeErr        = "考试时长应为 1 到 1440 之间的整数"
	AdminTimeFormatErrorMsg           = "请输入有效的考试时间（分钟）"
	AdminTimeFormatErrMsg             = "请输入考试时间（分钟）"
	AdminTypeCountRequiredErr         = "请至少设置一种题型的数量"
	AdminEndTimeInvalidErr            = "结束时间必须大于开始时间30分钟以上"
	AdminNoUsersSelectedForConfirmMsg = "请先完成选择用户"
	AdminOtherUsersLabel              = "其他用户:"

	AdminNoAnswerText   = "未提供答案"
	AdminAnswerHintText = "答案：如上"
	AdminAnswerPrefix   = "答案："

	AdminQuestionSelectTitleTemplate = "选择题目（%s）"
	AdminTypeDistributionLabel       = "📊 题型分配：%s"
	AdminExamDurationSummaryTemplate = "⏱️ 考试时长：%d 分钟"
)

// ==================== 我的考试相关常量 ====================
const (
	MyExamsTitleText           = "📝 我的考试"
	MyExamsNoDataText          = "暂无考试"
	MyExamsStartExamBtnText    = "开始考试"
	MyExamsContinueExamBtnText = "继续考试"
	MyExamsViewDetailsBtnText  = "查看详情"
	MyExamsNotOpenBtnText      = "未开放"
	MyExamsConfirmSubmitTitle  = "确认交卷"
	MyExamsConfirmSubmitMsg    = "确定要交卷吗？交卷后将显示得分。"
	MyExamsResultDialogTitle   = "考试结果"
	MyExamsShowAnswerBtnText   = "点击显示答案"
	MyExamsHideAnswerBtnText   = "点击隐藏答案"
	MyExamsPrevBtnText         = "上一题"
	MyExamsNextBtnText         = "下一题"
	MyExamsDetailDialogTitle   = "考试详情"
	MyExamsPauseExamBtnText    = "暂停考试"
	MyExamsPauseSuccessMsg     = "考试已暂停"
	MyExamsSubmitBtnText       = "交卷"
	MyExamsScoreResultFormat   = "得分: %.1f / 100\n正确: %d / %d"
)

// ==================== 考试模板管理相关常量 ====================
const (
	TemplateManageTitleText            = "📋 考试模板管理"
	TemplateManageNoDataText           = "暂无考试模板"
	TemplateManagePleaseLoginMsg       = "请先登录"
	TemplateManageSuccessMsgType       = "成功"
	TemplateManageErrorMsgType         = "错误"
	TemplateManageInfoMsgType          = "提示"
	TemplateStatusDraftText            = "草稿"
	TemplateStatusActiveText           = "进行中"
	TemplateStatusExpiredText          = "已过期"
	TemplateInfoQuestionCountLabel     = "题目数: %d"
	TemplateInfoDurationLabel          = "时长: %d分钟"
	TemplateInfoSourceLabel            = "来源: %s"
	TemplateInfoTypePrefix             = "题型:"
	TemplateInfoStartTimeLabel         = "开始: %s"
	TemplateInfoEndTimeLabel           = "结束: %s"
	TemplateTypeSingleChoice           = "单选题%d"
	TemplateTypeMultiChoice            = "多选题%d"
	TemplateTypeJudge                  = "判断题%d"
	TemplateTypeFillIn                 = "填空题%d"
	TemplateTypeEssay                  = "问答题%d"
	TemplateEditBtnText                = "编辑"
	TemplateCancelExamBtnText          = "取消考试"
	TemplateExportResultsBtnText       = "导出结果"
	TemplateDeleteBtnText              = "删除"
	TemplateUpdateBtnText              = "更新"
	TemplateCancelBtnText              = "取消"
	TemplateEditDialogTitle            = "编辑考试模板"
	TemplateExportResultsDialogTitle   = "导出考试结果"
	TemplateDeleteConfirmTitle         = "确认删除"
	TemplateCancelExamConfirmTitle     = "确认取消"
	TemplateEditTypeCountsTitle        = "各题型数量设置"
	TemplateEditExamNameLabel          = "考试名称："
	TemplateEditExamDurationLabel      = "考试时长（分钟）："
	TemplateDurationInvalidMsg         = "时长必须为正整数"
	TemplateUpdateSuccessMsg           = "模板更新成功"
	TemplateDeleteConfirmMsg           = "确定要删除考试模板 %s 吗？"
	TemplateDeleteSuccessMsg           = "模板删除成功"
	TemplateCancelExamConfirmMsg       = "确定要取消考试模板 %s 吗？取消后该模板下的考试记录将被删除。"
	TemplateCancelExamSuccessMsg       = "考试取消成功，影响 %d 个用户"
	TemplateExportResultsTemplateLabel = "考试模板: %s"
	TemplateExportFormatLabel          = "导出格式："
	TemplateCountEntryPlaceholder      = "0"
)

// ==================== 用户管理相关常量 ====================
const (
	UserManageTitleText             = "👥 用户管理"
	AdminManageTitleText            = "👑 管理员管理"
	UserManageCreateUserBtnText     = "➕ 创建用户"
	UserManageViewAdminsBtnText     = "👑 查看管理员"
	UserManageEditBtnText           = "编辑"
	UserManageDeleteBtnText         = "删除"
	CreateUserDialogTitle           = "创建用户"
	UpdateUserDialogTitle           = "编辑用户"
	UsernameEntryPlaceholder        = "用户名"
	PasswordEntryCreatePlaceholder  = "密码（至少6位）"
	PasswordEntryUpdatePlaceholder  = "新密码（留空则不修改）"
	UsernameFormItemLabel           = "用户名："
	PasswordFormItemLabel           = "密码："
	RoleFormItemLabel               = "角色："
	CreateUserSubmitText            = "创建"
	UpdateUserSubmitText            = "更新"
	UserManageNoAdminPermissionMsg  = "只有管理员可以查看用户列表"
	AdminManageNoAdminPermissionMsg = "只有管理员可以查看管理员列表"
	UserManageNoUsersMsg            = "暂无用户"
	AdminManageNoAdminsMsg          = "暂无管理员"
	UserManagePageNoVisibleMsg      = "当前页没有可显示的用户" // 当前页用户全部被过滤规则（superadmin/系统用户）排除时提示
	UserManageDeleteConfirmMsg      = "确定要删除用户 %s 吗？"
	UserManageEmptyFieldsMsg        = "用户名和密码不能为空"
	UserManagePasswordLengthMsg     = "密码长度至少 6 位"
	UserManageCreateSuccessMsg      = "用户 %s 创建成功"
	UserManageUpdateSuccessMsg      = "用户更新成功"
	UserManageDeleteConfirmTitle    = "确认删除"
)

// ==================== 列表分页相关常量 ====================
// 用户管理/管理员管理列表共用（服务端分页：limit/offset，total 为服务器总条数）。
const (
	PaginationPageSize     = 20 // 列表分页每页条数
	PaginationPrevBtnText  = "上一页"
	PaginationNextBtnText  = "下一页"
	PaginationInfoTemplate = "共 %d 条 · 第 %d/%d 页"
)

// ==================== 练习页面相关常量 ====================
const (
	PracticePrevBtnText             = "上一题"
	PracticeNextBtnText             = "下一题"
	PracticeSubmitBtnText           = "提交"
	PracticeReturnTypeBtnText       = "返回题型"
	PracticeDeleteCurrentBtnText    = "删除本题"
	PracticeDeleteRecordBtnText     = "删除记录"
	PracticeShowAnswerBtnText       = "点击显示答案"
	PracticeHideAnswerBtnText       = "点击隐藏答案"
	PracticeDifficultyLabel         = "难度: 普通"
	PracticeConfirmDialogTitle      = "提示"
	PracticeDeleteCurrentConfirmMsg = "确定要将本题从当前练习集中移除吗？"
	PracticeDeleteRecordConfirmMsg  = "确定要清空本次练习的所有答题记录和对错统计吗？"
	PracticeQuestionModalTitle      = "题目导航"
	PracticeModalCloseBtnText       = "关闭"
)

// ==================== 搜索页面相关常量 ====================
const (
	SearchBtnText              = "搜索"
	SearchPageTitleText        = "搜索本题库"
	SearchEmptyResultMsg       = "未找到相关题目"
	SearchResultCountMsgFormat = "找到 %d 个结果"
	QuestionIDHeaderFormat     = "第%s题"
	SearchInputPlaceholderText = "请输入题目关键词"
	DefaultBankNameText        = "未命名题库"
	BankTitlePrefix            = "📖 "
	FilterTypeAllText          = "全部题型"
	FilterTypeSingleChoiceText = "单选题"
	FilterTypeMultiChoiceText  = "多选题"
	FilterTypeJudgeText        = "判断题"
	FilterTypeFillInText       = "填空题"
	FilterTypeEssayText        = "问答题"
	FilterSelectedSuffixText   = " ✓"
)
