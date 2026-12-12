// bugzia-notes —— 独立桌面便签应用（Go + Wails v3）。
// 设计：docs/project/全局/archive/2026-11-16-bugzia-notes-app-design.md
package main

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"bugzia-notes/internal/autostart"
	"bugzia-notes/internal/cmdwin"
	"bugzia-notes/internal/hotkey"
	"bugzia-notes/internal/instance"
	"bugzia-notes/internal/model"
	"bugzia-notes/internal/quote"
	"bugzia-notes/internal/settingsui"
	"bugzia-notes/internal/store"
	"bugzia-notes/internal/updater"
	"bugzia-notes/internal/wiki"
	"bugzia-notes/internal/winutil"
	"bugzia-notes/internal/wm"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	instance.AcquireOrExit() // 二次启动：弹提示后退出

	dir := configDir()
	migrateLegacyDataDir(dir)
	st, err := store.New(dir)
	if err != nil {
		log.Fatalf("初始化存储失败: %v", err)
	}

	picDir := pictureDir()
	gcPictures(picDir, st) // 启动 GC：无引用图片即删（v4.2.0，窗口恢复前执行）

	hotkeyMgr := &hotkey.Manager{}
	ops := &wailsOps{suppressMove: map[string]bool{}, animDone: map[string]chan struct{}{}, dragSessions: map[string]chan struct{}{}}
	ctl := wm.NewController(ops, st)
	ops.ctl = ctl

	// toggleMottoFn 语录面板入口闭包（v4.4.0）：声明在前、app/svc 就绪后赋值；
	// 闭包捕获变量本身，热键注册（rebindHotkeys）时必已就绪
	var toggleMottoFn func()
	// toggleMottoAreaFn 语录区切换入口闭包（v5.2.0）：同 toggleMottoFn 模式
	var toggleMottoAreaFn func()
	// toggleKnowledgeFn 知识卡片面板入口闭包（v5.1.0）：同 toggleMottoFn 模式
	var toggleKnowledgeFn func()
	// toggleCmdFn cmd 窗口入口闭包（v4.8.0）：Toggle 内部含最长 4s 拉起轮询，
	// 必须 goroutine 化，不能阻塞 wails 主线程（InvokeAsync 回调栈）。
	toggleCmdFn := func() { go cmdwin.Toggle(dir, cmdWorkDir(st)) }
	hotkeyFire := func(id int) {
		application.InvokeAsync(func() { dispatchHotkey(ctl, id, toggleMottoFn, toggleMottoAreaFn, toggleCmdFn, toggleKnowledgeFn) })
	}

	// 更新器：GitHub Releases 检查 + 自更新
	//（检查/下载走 releases.atom 与 latest/download 直链，不受 API 匿名配额限制；
	// spec: docs/project/全局/2026-11-18-github-release-auto-update-design.md）
	upd := &updater.Config{
		RepoBase:  "https://github.com/bug-zi/bugzia-notes",
		AssetName: "bugzia-notes.exe",
		DataDir:   dir,
		Current:   settingsui.Version,
	}

	svc := settingsui.NewService(st, ctl, hotkeyMgr, hotkeyFire, picDir,
		quote.ResolveDBPath(userConfigDirSafe()),
		wiki.ResolveDBPath(userConfigDirSafe()), wiki.ResolveDataDir(userConfigDirSafe()))

	app := application.New(application.Options{
		Name: "bugzia-notes",
		Icon: appIconBytes(), // 应用/窗口/任务栏图标（程序化生成，不引二进制资源）
		Assets: application.AssetOptions{
			Handler: pictureHandler(picDir, application.BundledAssetFileServer(assets)),
		},
		Services: []application.Service{
			application.NewService(svc),
		},
		// 托盘常驻应用：关掉最后一张便签窗口绝不能让进程退出
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
		},
	})
	ops.app = app
	svc.SetUpdateCheck(func(manual bool) map[string]any { return updateFlow(upd, app, manual) })
	svc.SetOpenChangelog(func() { openChangelog(app) })
	svc.SetEmitMottoStyle(func(ms model.MottoStyle) {
		application.InvokeAsync(func() {
			if w := lookupWindow(app, "motto"); w != nil {
				w.EmitEvent("motto:style", ms)
			}
		})
	})
	svc.SetEmitKnowledgeStyle(func(ks model.KnowledgeStyle) {
		application.InvokeAsync(func() {
			if w := lookupWindow(app, "knowledge"); w != nil {
				w.EmitEvent("knowledge:style", ks)
			}
		})
	})
	toggleMottoFn = func() { toggleMotto(app, svc, st) }
	toggleMottoAreaFn = func() { toggleMottoArea(app, svc, st) }
	toggleKnowledgeFn = func() { toggleKnowledge(app, svc, st) }

	// 首次运行（本应用尚无 settings.json）自动迁移 bugzia 配置
	//（便签样式默认 + 便签三键；summon 属输入条不迁移）
	if _, err := os.Stat(st.SettingsPath()); os.IsNotExist(err) {
		report := settingsui.MigrateBugziaConfigFull(st, ctl, hotkeyMgr, hotkeyFire)
		if rerr, ok := report["error"]; ok {
			log.Printf("[migrate] bugzia 配置迁移失败: %v", rerr)
		} else {
			log.Printf("[migrate] bugzia 配置已迁移: %+v", report)
		}
	}

	initTray(app, svc, st, toggleCmdFn)
	wireNoteEvents(app, ctl, svc, picDir)

	// 自启动条目自愈：exe 被挪动后把 Run 值整串重写为当前路径
	//（失败仅记日志，不阻塞启动；spec §7）
	if err := autostart.SelfHeal(); err != nil {
		log.Println("[autostart] 自愈失败:", err)
	}

	// 全局快捷键（默认键位沿用 bugzia；设置窗口可改）
	rebindHotkeys(hotkeyMgr, st.Settings().Hotkeys, ctl, toggleMottoFn, toggleMottoAreaFn, toggleCmdFn, toggleKnowledgeFn)

	// 恢复便签。必须放后台 goroutine：同步调用会让 HWNDByTitleWait
	// 阻塞 main goroutine，而窗口要等下面的 app.Run() 启动主循环才真正
	// 创建——互相等死，启动恢复的便签一直拿不到 TOOLWINDOW/blur-behind
	// --silent（自启动）：预建隐藏窗口，召唤零延迟
	if launchSilent(os.Args[1:]) {
		go ctl.StartHidden()
	} else {
		go ctl.Start()
	}

	// 后台检查更新：延迟 5s 等主循环就绪；启动前清理上次更新中断的残留
	//（弹框 Show 内部 InvokeSync，goroutine 调用安全）
	go func() {
		time.Sleep(5 * time.Second)
		if d := updater.ExeDir(); d != "" {
			updater.CleanupStale(d)
		}
		updateFlow(upd, app, false)
	}()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}

	// 退出清理（托盘「退出」或主循环结束后；更新重启同路径）
	// 空便签自动销毁（v4.3.0）：先于 st.Close()，scheduleSave 由 flush 落盘
	if n := ctl.DestroyEmptyNotes(); n > 0 {
		log.Printf("[exit] 已清理空便签 %d 张", n)
	}
	hotkeyMgr.Stop()
	st.Close()
}

// launchSilent 命令行含 --silent 时为静默启动（仅自启动条目携带；
// 手动双击/快捷方式不带，行为与现状一致）。
func launchSilent(args []string) bool {
	for _, a := range args {
		if a == "--silent" {
			return true
		}
	}
	return false
}

// gcPictures 启动时清理 picture 目录中无引用的图片文件（便签+回收站均不引用，
// v4.2.0 spec §6）。失败仅记日志，不阻塞启动。
func gcPictures(dir string, st *store.Store) {
	removed, err := store.GCPictures(dir, store.ReferencedPictures(st))
	if err != nil {
		log.Printf("[gc] 图片清理失败: %v", err)
		return
	}
	if removed > 0 {
		log.Printf("[gc] 已清理无引用图片 %d 个", removed)
	}
}

func dispatchHotkey(ctl *wm.Controller, id int, toggleMottoFn, toggleMottoAreaFn, toggleCmdFn, toggleKnowledgeFn func()) {
	switch id {
	case hotkey.IDToggle:
		ctl.ToggleMainSet() // v2.2.0：集合切换（主便签 + 自由便签），辅助键不受影响
	case hotkey.IDMain:
		ctl.CreateOrSummonFree() // v2.1.0：回归「新建便签」，有隐藏自由便签先召唤最近一张
	case hotkey.IDKill:
		ctl.DestroyCurrent()
	case hotkey.IDAux1:
		ctl.ToggleSlot(1)
	case hotkey.IDAux2:
		ctl.ToggleSlot(2)
	case hotkey.IDAux3:
		ctl.ToggleSlot(3)
	case hotkey.IDAux4:
		ctl.ToggleSlot(4)
	case hotkey.IDAux5:
		ctl.ToggleSlot(5)
	case hotkey.IDMotto:
		if toggleMottoFn != nil { // 装配早期理论上不会触发，守卫兜底
			toggleMottoFn() // v4.4.0：语录面板召唤/收起
		}
	case hotkey.IDMottoArea:
		if toggleMottoAreaFn != nil { // 装配早期理论上不会触发，守卫兜底
			toggleMottoAreaFn() // v5.2.0：语录区切换（草稿区/沉淀区）
		}
	case hotkey.IDCmd:
		if toggleCmdFn != nil { // 装配早期理论上不会触发，守卫兜底
			toggleCmdFn() // v4.8.0：cmd 窗口召唤/隐藏
		}
	case hotkey.IDKnowledge:
		if toggleKnowledgeFn != nil { // 装配早期理论上不会触发，守卫兜底
			toggleKnowledgeFn() // v5.1.0：知识卡片面板召唤/收起
		}
	}
}

func rebindHotkeys(mgr *hotkey.Manager, hs model.HotkeySettings, ctl *wm.Controller, toggleMottoFn, toggleMottoAreaFn, toggleCmdFn, toggleKnowledgeFn func()) {
	binds, err := hotkey.ParseAll(hs)
	if err != nil {
		log.Printf("默认快捷键解析失败（忽略）: %v", err)
		return
	}
	for id, rerr := range mgr.Apply(binds, func(id int) {
		application.InvokeAsync(func() { dispatchHotkey(ctl, id, toggleMottoFn, toggleMottoAreaFn, toggleCmdFn, toggleKnowledgeFn) })
	}) {
		// 键位被占用（例如 bugzia 桌面助手在运行）时降级：其余键照常生效
		log.Printf("[hotkey] %s 注册失败（可能被 bugzia 或其他程序占用）: %v",
			hotkey.Label(id), rerr)
	}
}

func initTray(app *application.App, svc *settingsui.Service, st *store.Store, toggleCmdFn func()) {
	tray := app.SystemTray.New()
	menu := application.NewMenu()
	mk := func(label string, fn func()) *application.MenuItem {
		item := menu.Add(label)
		item.OnClick(func(*application.Context) {
			application.InvokeAsync(fn)
		})
		return item
	}
	_ = mk("回收站", func() { openTrash(app) })
	_ = mk("记事簿", func() { openLogbook(app) })
	_ = mk("语录", func() { toggleMotto(app, svc, st) })
	_ = mk("知识卡片", func() { toggleKnowledge(app, svc, st) }) // v5.1.0：与 alt+9 同一入口
	_ = mk("cmd 窗口", func() { toggleCmdFn() })             // v4.8.0：与 alt+1 同一入口
	_ = mk("设置", func() { openSettings(app) })
	menu.AddSeparator()
	quitBtn := menu.Add("退出")
	quitBtn.OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
}

// openSettings 打开设置窗口（单例：已存在则显示并聚焦，避免叠开多份）。
func openSettings(app *application.App) {
	if win := lookupWindow(app, "settings"); win != nil {
		win.Show()
		win.Focus()
		return
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            "settings",
		Title:           "bugzia-notes 设置",
		URL:             "/",
		Width:           480,
		Height:          720,
		DevToolsEnabled: true,
	})
}

// openTrash 打开回收站窗口（单例，窗体参数对齐设置窗口）。
func openTrash(app *application.App) {
	if win := lookupWindow(app, "trash"); win != nil {
		win.Show()
		win.Focus()
		return
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            "trash",
		Title:           "bugzia-notes 回收站",
		URL:             "/trash.html",
		Width:           420,
		Height:          520,
		DevToolsEnabled: true,
	})
}

// openChangelog 打开更新日志窗口（单例，窗体参数对齐回收站窗口）。
func openChangelog(app *application.App) {
	if win := lookupWindow(app, "changelog"); win != nil {
		win.Show()
		win.Focus()
		return
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            "changelog",
		Title:           "bugzia-notes 更新日志",
		URL:             "/changelog.html",
		Width:           460,
		Height:          600,
		DevToolsEnabled: true,
	})
}

// openLogbook 打开记事簿窗口（单例，窗体参数对齐回收站窗口；v4.0.0）。
func openLogbook(app *application.App) {
	if win := lookupWindow(app, "logbook"); win != nil {
		win.Show()
		win.Focus()
		return
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            "logbook",
		Title:           "bugzia-notes 记事簿",
		URL:             "/logbook.html",
		Width:           460,
		Height:          560,
		DevToolsEnabled: true,
	})
}

// ── 语录面板（v4.4.0）────────────────────────────────────────────

// panelGeomTracker 面板几何捕获与持久化（v5.3.0）：WindowDidMove/WindowDidResize
// 更新内存，800ms 无新变化才写 settings.json（拖动过程不刷盘）。读改写
// SaveSettingsNow 与设置窗口并发为最后写者胜，同 ApplyMottoStyle 模式。
// 语录/知识卡片各一份实例，apply 落到各自 Settings 字段。
type panelGeomTracker struct {
	mu        sync.Mutex
	x, y, w, h int
	timer     *time.Timer
	st        *store.Store
	apply     func(s *model.Settings, g model.PanelGeom)
}

func newPanelGeomTracker(st *store.Store, apply func(s *model.Settings, g model.PanelGeom)) *panelGeomTracker {
	return &panelGeomTracker{st: st, apply: apply}
}

// track 更新内存几何并重置 800ms 防抖；到时读改写落盘。
func (t *panelGeomTracker) track(x, y, w, h int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.x, t.y, t.w, t.h = x, y, w, h
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(800*time.Millisecond, func() {
		t.mu.Lock()
		g := model.PanelGeom{X: t.x, Y: t.y, W: t.w, H: t.h}
		t.mu.Unlock()
		cur := t.st.Settings()
		t.apply(&cur, g)
		_ = t.st.SaveSettingsNow(cur)
	})
}

// clampPanelDim 面板尺寸 clamp（手编 settings.json 脏值兜底）：非正值回退
// def，[200, 4000] 之外裁到界内。
func clampPanelDim(v, def int) int {
	if v <= 0 {
		return def
	}
	if v < 200 {
		return 200
	}
	if v > 4000 {
		return 4000
	}
	return v
}

// panelRestoreGeom 读持久化几何并 clamp + 屏外守卫（v5.0.1 同款判据）：
// W==0 未记录 或 恢复矩形完全屏外（换分辨率/拔显示器）→ 回退零值（建窗
// 走默认尺寸+主屏居中）。只影响恢复值不改写库，用户下次调好自然覆盖。
func panelRestoreGeom(g model.PanelGeom, defW, defH int) model.PanelGeom {
	if g.W <= 0 {
		return model.PanelGeom{}
	}
	w, h := clampPanelDim(g.W, defW), clampPanelDim(g.H, defH)
	vx, vy, vw, vh, ok := winutil.VirtualScreenRect()
	if winutil.RectFullyOffscreen(g.X, g.Y, w, h, vx, vy, vw, vh, ok) {
		return model.PanelGeom{}
	}
	return model.PanelGeom{X: g.X, Y: g.Y, W: w, H: h}
}

// mottoArea 语录面板当前显示区（v5.2.0，v5.4.0 起召唤默认改为 draft）：
// main 侧权威，进程内不落盘。alt+0/托盘「语录」召唤固定 draft；alt+shift+0
// 召唤路径固定 draft、可见切换路径翻转。hydrate 载荷带 area，前端以载荷为准。
var mottoArea = "settled"

// hydrateMotto 按区读库并推 motto:hydrate（goroutine 读 + InvokeAsync 回主
// 线程发事件，同旧 toggleMotto 读库路径；busy_timeout 最坏 2s 不卡主线程）。
func hydrateMotto(app *application.App, svc *settingsui.Service, area string) {
	go func() {
		payload := svc.ListMottos(area)
		application.InvokeAsync(func() {
			if w := lookupWindow(app, "motto"); w != nil {
				w.EmitEvent("motto:hydrate", payload)
			}
		})
	}()
}

// toggleMotto 语录面板召唤/收起（快捷键 alt+0 与托盘「语录」同一入口）：
// 窗口不存在 → 建窗（置顶，记忆位置或默认居中；首屏数据由前端 load 拉取）
// 并重置区为 draft（v5.4.0 起召唤默认草稿区，原为 settled）；隐藏 →
// Show+Focus 后按区读库推 motto:hydrate（重新洗牌）；可见 → Hide。读库走
// goroutine（hydrateMotto 内部处理，不卡主线程）。
func toggleMotto(app *application.App, svc *settingsui.Service, st *store.Store) {
	win := lookupWindow(app, "motto")
	if win == nil {
		mottoArea = "draft"
		createMottoWindow(app, st)
		return
	}
	if win.IsVisible() {
		win.Hide()
		return
	}
	mottoArea = "draft"
	win.Show()
	win.Focus()
	hydrateMotto(app, svc, "draft")
}

// toggleMottoArea 语录区切换（快捷键 alt+shift+0，v5.2.0）：窗口不存在或
// 隐藏 → 召唤并显示草稿区（语义固定，无记忆状态）；可见 → 翻转到另一区
//（重新拉库洗牌随机起头）。收起仍归 alt+0。
func toggleMottoArea(app *application.App, svc *settingsui.Service, st *store.Store) {
	win := lookupWindow(app, "motto")
	if win != nil && win.IsVisible() {
		if mottoArea == "draft" {
			mottoArea = "settled"
		} else {
			mottoArea = "draft"
		}
		hydrateMotto(app, svc, mottoArea)
		return
	}
	mottoArea = "draft"
	if win == nil {
		createMottoWindow(app, st) // 首屏前端 load 拉 settled，ready 握手补推 draft
		return
	}
	win.Show()
	win.Focus()
	hydrateMotto(app, svc, "draft")
}

// createMottoWindow 建语录面板窗口（便签风格：无边框透明玫红圆角，默认
// 360x260——v5.2.0 加高容纳流转按钮行；v5.3.0 起尺寸+位置读 settings.json
// 持久化几何，拖动/缩放经 tracker 防抖回写）。首屏数据由前端页面 load 经
// Service.ListMottos 拉取——建窗后立即 EmitEvent 会在 webview 就绪前丢失
//（同便签 hydrate 时序教训）；此后每次召唤由 toggleMotto 推 motto:hydrate
//（此时窗口早已就绪）。
func createMottoWindow(app *application.App, st *store.Store) {
	const defW, defH = 360, 260
	opts := application.WebviewWindowOptions{
		Name:            "motto",
		Title:           "bugzia-notes 语录",
		URL:             "/motto.html",
		Width:           defW,
		Height:          defH,
		Frameless:       true,
		BackgroundType:  application.BackgroundTypeTransparent,
		DevToolsEnabled: true,
		// 无持久化几何时不给 X/Y：默认 WindowCentered 主屏居中
	}
	if g := panelRestoreGeom(st.Settings().MottoPanel, defW, defH); g.W > 0 {
		opts.Width, opts.Height = g.W, g.H
		opts.X, opts.Y = g.X, g.Y
		opts.InitialPosition = application.WindowXY
	}
	win := app.Window.NewWithOptions(opts)
	win.SetAlwaysOnTop(true)
	mottoTrack := newPanelGeomTracker(st, func(s *model.Settings, g model.PanelGeom) { s.MottoPanel = g })
	trackWin := func(*application.WindowEvent) {
		x, y := win.Position()
		w, h := win.Size()
		mottoTrack.track(x, y, w, h)
	}
	win.OnWindowEvent(events.Common.WindowDidMove, trackWin)
	win.OnWindowEvent(events.Common.WindowDidResize, trackWin)
	win.Show()
	win.Focus()
}

// ── 知识卡片面板（v5.1.0）────────────────────────────────────────

// toggleKnowledge 知识卡片面板召唤/收起（快捷键 alt+9 与托盘「知识卡片」
// 同一入口）：窗口不存在 → 建窗（置顶，持久化几何或默认居中；首屏数据由
// 前端 load 拉取）；隐藏 → 读列表后 Show+Focus 并推 knowledge:hydrate（重新
// 读库，前端重洗牌）；可见 → Hide。读库走 goroutine（busy_timeout 最坏 2s，
// 不能卡主线程），完成后 InvokeAsync 回主线程发事件。
func toggleKnowledge(app *application.App, svc *settingsui.Service, st *store.Store) {
	win := lookupWindow(app, "knowledge")
	if win == nil {
		createKnowledgeWindow(app, st)
		return
	}
	if win.IsVisible() {
		win.Hide()
		return
	}
	win.Show()
	win.Focus()
	go func() {
		payload := svc.ListKnowledgeCards()
		application.InvokeAsync(func() {
			if w := lookupWindow(app, "knowledge"); w != nil {
				w.EmitEvent("knowledge:hydrate", payload)
			}
		})
	}()
}

// createKnowledgeWindow 建知识卡片面板窗口（便签风格：无边框透明圆角，默认
// 420x560 恒置顶；v5.3.0 起尺寸+位置读 settings.json 持久化几何，拖动/缩放
// 经 tracker 防抖回写，同语录面板）。首屏数据由前端页面 load 经
// Service.ListKnowledgeCards 拉取——建窗后立即 EmitEvent 会在 webview 就绪前
// 丢失（同语录面板时序教训）；此后每次召唤由 toggleKnowledge 推
// knowledge:hydrate（此时窗口早已就绪）。
func createKnowledgeWindow(app *application.App, st *store.Store) {
	const defW, defH = 420, 560
	opts := application.WebviewWindowOptions{
		Name:            "knowledge",
		Title:           "bugzia-notes 知识卡片",
		URL:             "/knowledge.html",
		Width:           defW,
		Height:          defH,
		Frameless:       true,
		BackgroundType:  application.BackgroundTypeTransparent,
		DevToolsEnabled: true,
		// 无持久化几何时不给 X/Y：默认 WindowCentered 主屏居中
	}
	if g := panelRestoreGeom(st.Settings().KnowledgePanel, defW, defH); g.W > 0 {
		opts.Width, opts.Height = g.W, g.H
		opts.X, opts.Y = g.X, g.Y
		opts.InitialPosition = application.WindowXY
	}
	win := app.Window.NewWithOptions(opts)
	win.SetAlwaysOnTop(true)
	knowledgeTrack := newPanelGeomTracker(st, func(s *model.Settings, g model.PanelGeom) { s.KnowledgePanel = g })
	trackWin := func(*application.WindowEvent) {
		x, y := win.Position()
		w, h := win.Size()
		knowledgeTrack.track(x, y, w, h)
	}
	win.OnWindowEvent(events.Common.WindowDidMove, trackWin)
	win.OnWindowEvent(events.Common.WindowDidResize, trackWin)
	win.Show()
	win.Focus()
}

// ── 便签设置面板（v4.7.0）────────────────────────────────────────

// stylePanelPos 设置面板窗口进程内位置记忆：WindowDidMove 更新，关闭再开
// 回同一位置；不跨重启持久化（同 mottoPos 模式）。
var stylePanelPos struct {
	x, y int
	set  bool
}

// stylePanelTarget 面板当前目标便签 id（""=无）。toggle 判断与 wailsOps.Hydrate
// 中继都依赖它；销毁路径显式清空。
var stylePanelTarget string

// toggleStylePanel 便签设置面板开关（便签「设置」按钮唯一入口，v4.7.0）：
// 窗口可见且目标就是本便签 → Hide（toggle，同语录面板习惯）；否则打开/切目标。
// 打开路径统一 stylePanelTarget = id + HydrateTo(id)——面板数据经 wailsOps.Hydrate
// 的 stylepanel 中继到达（建窗首屏 webview 未就绪会丢，由前端 stylepanel:ready
// 回推兜底）；切目标/召唤时窗口不挪位置。
func toggleStylePanel(app *application.App, ctl *wm.Controller, id string) {
	win := lookupWindow(app, "stylepanel")
	if win != nil && win.IsVisible() && stylePanelTarget == id {
		win.Hide()
		return
	}
	stylePanelTarget = id
	if win == nil {
		createStylePanelWindow(app, id)
		return
	}
	ctl.HydrateTo(id) // 隐藏=召唤 / 可见异目标=原地切目标，均先重推数据
	if !win.IsVisible() {
		win.Show()
		win.Focus()
	}
}

// createStylePanelWindow 建设置面板窗口（无边框透明深色卡片 320×420 恒置顶）。
// 首屏数据：前端 load 经 GetStylePanel 拉取 + 发 stylepanel:ready 回推
//（建窗后立即 EmitEvent 会在 webview 就绪前丢失，同语录面板教训）。
// 首开位置 = 目标便签窗口实时位置右下偏移 (28,28)，不钳屏（同语录面板哲学）；
// 有位置记忆则记忆优先（拖过就跟人走，不再跟便签）。
func createStylePanelWindow(app *application.App, id string) {
	opts := application.WebviewWindowOptions{
		Name:            "stylepanel",
		Title:           "bugzia-notes 便签设置",
		URL:             "/stylepanel.html?id=" + id,
		Width:           320,
		Height:          420,
		Frameless:       true,
		BackgroundType:  application.BackgroundTypeTransparent,
		DevToolsEnabled: true,
	}
	if stylePanelPos.set {
		opts.X, opts.Y = stylePanelPos.x, stylePanelPos.y
		opts.InitialPosition = application.WindowXY
	} else if nw := lookupWindow(app, id); nw != nil {
		x, y := nw.Position()
		opts.X, opts.Y = x+28, y+28
		opts.InitialPosition = application.WindowXY
	}
	win := app.Window.NewWithOptions(opts)
	win.SetAlwaysOnTop(true)
	win.OnWindowEvent(events.Common.WindowDidMove, func(*application.WindowEvent) {
		mx, my := win.Position()
		stylePanelPos.x, stylePanelPos.y, stylePanelPos.set = mx, my, true
	})
	win.Show()
	win.Focus()
}

func lookupWindow(app *application.App, name string) *application.WebviewWindow {
	w, ok := app.Window.GetByName(name)
	if !ok {
		return nil
	}
	wv, _ := w.(*application.WebviewWindow)
	return wv
}

// appIconBytes 程序化生成应用图标：玫红圆角方块 + 三条白色横线（便签意象）。
func appIconBytes() []byte {
	const s = 32
	const radius = 6
	rose := color.NRGBA{R: 201, G: 88, B: 119, A: 255}
	line := color.NRGBA{R: 255, G: 255, B: 255, A: 235}
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	r := float64(radius)
	inIcon := func(x, y int) bool {
		fx, fy := float64(x)+0.5, float64(y)+0.5
		cx, cy := cornerClamp(fx, s, r), cornerClamp(fy, s, r)
		dx, dy := fx-cx, fy-cy
		return dx*dx+dy*dy <= r*r
	}
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			if inIcon(x, y) {
				img.Set(x, y, rose)
			}
		}
	}
	for _, y := range []int{11, 16, 21} {
		for x := 7; x < 25; x++ {
			if inIcon(x, y) {
				img.Set(x, y, line)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func cornerClamp(v float64, size int, r float64) float64 {
	lo, hi := r, float64(size)-r
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// wireNoteEvents 便签窗口前端事件 → 控制器（所有载荷带 id，控制器只认自己的）。
func wireNoteEvents(app *application.App, ctl *wm.Controller, svc *settingsui.Service, picDir string) {
	on := func(name string, fn func(m map[string]any)) {
		app.Event.On(name, func(e *application.CustomEvent) {
			log.Printf("[event] %s sender=%s", name, e.Sender)
			m, _ := e.Data.(map[string]any)
			application.InvokeAsync(func() { fn(m) })
		})
	}
	on("note:ready", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.HydrateTo(id)
		}
	})
	on("note:changed", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.SetContent(id, evStr(m, "content"))
		}
	})
	on("note:renamed", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.SetTitle(id, evStr(m, "title"))
		}
	})
	on("note:pintoggle", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.TogglePinned(id)
		}
	})
	on("note:fixedtoggle", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.ToggleFixed(id)
		}
	})
	on("note:destroyed", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.ConfirmDestroy(id)
			if stylePanelTarget == id { // 目标被销毁：面板自动关闭（v4.7.0）
				stylePanelTarget = ""
				if win := lookupWindow(app, "stylepanel"); win != nil {
					win.Hide()
				}
			}
		}
	})
	on("note:confirm-closed", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.CancelConfirm(id)
		}
	})
	on("note:cancel", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.CancelEdit(id)
		}
	})
	on("note:todo-check", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			ctl.CheckTodo(id, evStr(m, "category"), evStr(m, "text"))
		}
	})
	on("note:openlink", func(m map[string]any) {
		url := evStr(m, "url")
		// 渲染器已只放行 http/https，Go 侧复核前缀（纵深防御）
		if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
			if err := app.Browser.OpenURL(url); err != nil {
				log.Printf("[openlink] 打开失败: %v", err)
			}
		}
	})
	on("note:openimage", func(m map[string]any) {
		name := evStr(m, "name")
		// 前端只对严格格式 token 渲染 <img>，Go 侧复核（纵深防御，同 note:openlink）
		if !store.IsPictureName(name) {
			return
		}
		p := filepath.Join(picDir, name)
		if _, err := os.Stat(p); err != nil {
			return
		}
		if err := app.Browser.OpenFile(p); err != nil {
			log.Printf("[openimage] 打开失败: %v", err)
		}
	})
	on("note:stylepanel", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			toggleStylePanel(app, ctl, id)
		}
	})
	on("stylepanel:ready", func(m map[string]any) {
		if id := evStr(m, "id"); id != "" {
			// 就绪回推（幂等）：建窗时序双保险。就绪前目标已被切换时以
			// main 侧 stylePanelTarget 为准纠偏（面板收 hydrate 整体采纳）
			if target := stylePanelTarget; target != "" && target != id {
				ctl.HydrateTo(target)
			} else {
				ctl.HydrateTo(id)
			}
		}
	})
	on("stylepanel:close", func(m map[string]any) {
		if win := lookupWindow(app, "stylepanel"); win != nil {
			win.Hide()
		}
	})
	on("motto:ready", func(m map[string]any) {
		// 前端首屏 load 固定拉 draft（v5.4.0 起召唤默认草稿区）：main 侧权威
		// 区非 draft 时 ready 后补推一次；draft 不推省一次读库。现两建窗入口
		//（alt+0/托盘、alt+shift+0）均为 draft，此推送为纯防御，保留应对未来入口
		if mottoArea != "draft" {
			hydrateMotto(app, svc, mottoArea)
		}
	})
}

func evStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// pictureHandler 拦截 /picture/<名> 请求从磁盘读图返回（v4.2.0 方案 A）。
// 严格文件名校验防路径穿越（宽松白名单会放行「..」）；图片路径但不合法或
// 不存在直接 404，不落入内嵌资产；其余请求原样转发。
func pictureHandler(dir string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/picture/") {
			name := strings.TrimPrefix(r.URL.Path, "/picture/")
			if store.IsPictureName(name) {
				p := filepath.Join(dir, name)
				if _, err := os.Stat(p); err == nil {
					http.ServeFile(w, r, p)
					return
				}
			}
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// updateFlow 更新检查主流程（spec §5 状态机）。manual=false 时除「有新版弹框」
// 外一律静默（网络失败/已是最新只记日志），manual=true 每个终点都有明确反馈。
func updateFlow(upd *updater.Config, app *application.App, manual bool) map[string]any {
	if !manual && !updater.ShouldCheck(upd.DataDir) {
		return map[string]any{"status": "skipped"}
	}
	updater.MarkChecked(upd.DataDir)
	rel, err := updater.Latest(upd)
	if err != nil {
		if manual {
			return map[string]any{"status": "error", "error": err.Error()}
		}
		log.Println("[update] 检查失败:", err)
		return map[string]any{"status": "error", "error": err.Error()}
	}
	newer, err := updater.IsNewer(rel.Tag, upd.Current)
	if err != nil {
		if manual {
			return map[string]any{"status": "error", "error": err.Error()}
		}
		log.Println("[update] 版本比较失败:", err)
		return map[string]any{"status": "error", "error": err.Error()}
	}
	if !newer {
		if manual {
			return map[string]any{"status": "latest"}
		}
		return map[string]any{"status": "latest"}
	}
	promptUpdate(app, upd, rel)
	return map[string]any{"status": "has_update", "version": rel.Tag}
}

// promptUpdate 弹「更新 / 跳过」确认框；文案含未钉便签警示（spec §5）。
func promptUpdate(app *application.App, upd *updater.Config, rel *updater.Release) {
	dlg := app.Dialog.Question()
	dlg.SetTitle("发现新版本 " + rel.Tag)
	dlg.Message = fmt.Sprintf("最新版 %s，当前 %s。\n\n更新将重启应用，未置顶的临时便签会消失。",
		rel.Tag, upd.Current)
	yes := dlg.AddButton("更新")
	yes.SetAsDefault()
	yes.OnClick(func() { go applyUpdate(app, upd, rel) })
	dlg.AddButton("跳过").SetAsCancel()
	dlg.Show()
}

// applyUpdate 下载新 exe → 写替换脚本并启动分离进程 → 退出应用。
// 下载失败给警告框（重试/打开发布页/取消）。
func applyUpdate(app *application.App, upd *updater.Config, rel *updater.Release) {
	exe, err := os.Executable()
	if err != nil {
		updateFailDialog(app, "获取程序路径失败: "+err.Error())
		return
	}
	updatePath, err := updater.Download(upd, rel, filepath.Dir(exe))
	if err != nil {
		log.Println("[update] 下载失败:", err)
		dlg := app.Dialog.Warning()
		dlg.SetTitle("更新下载失败")
		dlg.Message = err.Error()
		retry := dlg.AddButton("重试")
		retry.SetAsDefault()
		retry.OnClick(func() { go applyUpdate(app, upd, rel) })
		open := dlg.AddButton("打开发布页")
		open.OnClick(func() { _ = app.Browser.OpenURL(upd.ReleasesPage()) })
		dlg.AddButton("取消").SetAsCancel()
		dlg.Show()
		return
	}
	if err := updater.Apply(exe, updatePath); err != nil {
		updateFailDialog(app, "启动更新脚本失败: "+err.Error())
		return
	}
	log.Printf("[update] 新版 %s 已就位，应用退出并替换", rel.Tag)
	app.Quit()
}

func updateFailDialog(app *application.App, msg string) {
	dlg := app.Dialog.Error()
	dlg.SetTitle("更新失败")
	dlg.Message = msg + "（当前版本不受影响，可继续使用）"
	dlg.AddButton("确定").SetAsDefault()
	dlg.Show()
}

// ── wailsOps：WindowOps 的 Wails 实现 ──────────────────────────────────

type wailsOps struct {
	app    *application.App
	ctl    *wm.Controller
	animMu sync.Mutex
	// suppressMove 程序性移动标记：GlideNote 动画期间 WindowDidMove 不记为用户
	// 拖动。所有权属动画持有者（置位/结束清除），事件回调只读。主线程事件回调与
	// 动画 goroutine 都会访问，须经 animMu（动画内严禁持锁调用 SetPosition——
	// InvokeSync 等主线程会死锁）。
	suppressMove map[string]bool
	// animDone 进行中窗口动画的取消信号；同窗口新动画 close 旧信号取旧起新。
	animDone map[string]chan struct{}
	// dragSessions 拖动/缩放手势会话采样信号（v3.1.0）：Start 起 50ms 采样
	// goroutine，End/窗口消失即停。同窗口重复 Start 取旧起新；与动画 map 同类
	// 资源，共用 animMu 护表。
	dragSessions map[string]chan struct{}
}

func (o *wailsOps) lookup(id string) *application.WebviewWindow {
	w, ok := o.app.Window.GetByName(id)
	if !ok {
		return nil
	}
	wv, _ := w.(*application.WebviewWindow)
	return wv
}

func (o *wailsOps) CreateNoteWindow(rec model.NoteRecord, x, y, w, h int, hidden bool) {
	win := o.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:           rec.ID, // Name = Title = 便签 id（全局唯一，句柄查找依赖）
		Title:          rec.ID,
		URL:            "/note.html?id=" + rec.ID,
		Width:          w,
		Height:         h,
		Frameless:      true,
		BackgroundType: application.BackgroundTypeTransparent,
		// X/Y（DIP 逻辑像素，与装箱坐标系一致）+ WindowXY 必须在建窗选项里给：
		// 建窗是异步的，创建后再调 SetPosition 会因 impl==nil 被静默丢弃，
		// 且 InitialPosition 默认 WindowCentered 会强制居中
		X:               x,
		Y:               y,
		InitialPosition: application.WindowXY,
		Hidden:          true, // 定位完成再 Show，避免默认位置闪现（bugzia visible:false 同款）
		DevToolsEnabled: true, // 手测期排错用（F12）；交付前评估是否关闭
	})
	o.applyLayer(rec.ID, rec.Pinned)
	// Wails 建窗异步：CreateNoteWindow 可能在 app.Run() 主循环启动前被调用
	//（ctl.Start 恢复便签），冷启动慢时主循环 5 秒起不来会扑空，放宽到
	// 15 秒；HideFromTaskbar 依赖这里的句柄
	if hwnd, err := winutil.HWNDByTitleWait(rec.ID, 15*time.Second); err == nil {
		winutil.HideFromTaskbar(hwnd)
	} else {
		log.Println("[win] 取句柄失败:", err)
	}

	// 几何跟踪（Go 侧窗口事件，前端零参与）
	win.OnWindowEvent(events.Common.WindowDidMove, func(*application.WindowEvent) {
		o.animMu.Lock()
		sup := o.suppressMove[rec.ID]
		o.animMu.Unlock()
		if sup {
			return // 程序性移动（弹开动画）：不记为用户拖动
		}
		mx, my := win.Position()
		o.ctl.NoteMoved(rec.ID, mx, my)
	})
	win.OnWindowEvent(events.Common.WindowDidResize, func(*application.WindowEvent) {
		mw, mh := win.Size()
		o.ctl.NoteResized(rec.ID, mw, mh)
	})

	// 拖动/缩放手势会话（v3.1.0 实时挤开）：任一 Start 起 50ms 采样，任一 End
	// 停（探针实测 Start 恒 StartMove、End 恒 EndResize，故四事件全订阅）；
	// 权威记账与兜底弹开仍由去抖 WindowDidMove/WindowDidResize 承担。
	win.OnWindowEvent(events.Windows.WindowStartMove, func(*application.WindowEvent) {
		o.startDragSession(rec.ID)
	})
	win.OnWindowEvent(events.Windows.WindowEndMove, func(*application.WindowEvent) {
		o.stopDragSession(rec.ID)
	})
	win.OnWindowEvent(events.Windows.WindowStartResize, func(*application.WindowEvent) {
		o.startDragSession(rec.ID)
	})
	win.OnWindowEvent(events.Windows.WindowEndResize, func(*application.WindowEvent) {
		o.stopDragSession(rec.ID)
	})

	// hidden=true（静默启动预建）：保持隐藏，召唤时经 ShowNote 显示；
	// 其余路径建窗完成即显示（Hidden:true 选项只是防默认位置闪现）
	if !hidden {
		win.Show()
	}
}

func (o *wailsOps) applyLayer(id string, pinned bool) {
	win := o.lookup(id)
	if win == nil {
		return
	}
	win.SetAlwaysOnTop(pinned)
	if !pinned {
		if hwnd, err := winutil.HWNDByTitleWait(id, 2*time.Second); err == nil {
			winutil.SetBottom(hwnd)
		}
	}
}

func (o *wailsOps) Hydrate(id string, rec model.NoteRecord, style model.NoteStyle) {
	win := o.lookup(id)
	if win == nil {
		log.Printf("[hydrate] 窗口不存在: %s", id)
		return
	}
	payload := map[string]any{
		"id":        id,
		"content":   rec.Content,
		"pinned":    rec.Pinned,
		"fixed":     rec.Fixed,
		"md_render": rec.MDRender,
		"slot":      rec.Slot,
		"title":     rec.Title,
		"style":     style,
		"locked":    rec.Style != nil,
		"todoCats":  o.ctl.TodoCats(),
	}
	win.EmitEvent("note:hydrate", payload)
	// 设置面板中继（v4.7.0）：目标便签的每次重推同步给面板窗（载荷同形）。
	// 六推送点（锁/样式/MD/分类/标题/全局设置）全部经此天然覆盖；面板窗口
	// 不存在静默跳过；隐藏窗口收事件由语录面板流程实证，不做可见性过滤。
	if stylePanelTarget == id {
		if pw := lookupWindow(o.app, "stylepanel"); pw != nil {
			pw.EmitEvent("stylepanel:hydrate", payload)
		}
	}
	log.Printf("[hydrate] 已向 %s 推送生效样式 alpha=%v locked=%v", id, style.BgAlpha, rec.Style != nil)
}

func (o *wailsOps) RequestDestroyConfirm(id string) {
	if win := o.lookup(id); win != nil {
		// 确认浮层必须可交互：alt+z 可能在窗口失焦时按下，Show() 只 SW_SHOW
		// 不抢前台，首次 y/n 会撞上焦点过渡被吞（bugzia setFocus 同款）
		win.Focus()
		win.EmitEvent("note:destroy-confirm", map[string]any{"id": id})
	}
}

func (o *wailsOps) SetPinned(id string, pinned bool) {
	o.applyLayer(id, pinned)
	if win := o.lookup(id); win != nil {
		win.EmitEvent("note:pinned-sync", map[string]any{"id": id, "pinned": pinned})
	}
}

func (o *wailsOps) SetFixed(id string, fixed bool) {
	if win := o.lookup(id); win != nil {
		win.EmitEvent("note:fixed-sync", map[string]any{"id": id, "fixed": fixed})
	}
}

func (o *wailsOps) ShowNote(id string) {
	if win := o.lookup(id); win != nil {
		win.Show()
	}
}

func (o *wailsOps) HideNote(id string) {
	if win := o.lookup(id); win != nil {
		win.Hide()
	}
}

func (o *wailsOps) CloseNote(id string) {
	if win := o.lookup(id); win != nil {
		win.Close()
	}
}

func (o *wailsOps) FocusNote(id string) {
	if win := o.lookup(id); win != nil {
		win.Focus()
	}
}

const (
	glideStepMs = 16
	dragTickMs  = 50
)

// VirtualScreen 虚拟屏逻辑边界（v5.0.1 屏外守卫）。
func (o *wailsOps) VirtualScreen() (int, int, int, int, bool) {
	return winutil.VirtualScreenRect()
}

// GlideNote 弹开动画：步进 tween（easeOutCubic），全程抑制 WindowDidMove 记账；
// 同窗口再次调用 close 旧取消信号取旧起新。锁只护 map 访问，SetPosition 在锁外
// （持锁 InvokeSync 等主线程会死锁）。
func (o *wailsOps) GlideNote(id string, x, y, delayMs, ms int) {
	o.animMu.Lock()
	if done, ok := o.animDone[id]; ok {
		close(done)
	}
	done := make(chan struct{})
	o.animDone[id] = done
	o.suppressMove[id] = true
	o.animMu.Unlock()

	go func() {
		if delayMs > 0 {
			select {
			case <-done:
				o.finishGlide(id, done)
				return
			case <-time.After(time.Duration(delayMs) * time.Millisecond):
			}
		}
		win := o.lookup(id)
		if win == nil {
			o.finishGlide(id, done)
			return
		}
		sx, sy := win.Position()
		steps := ms / glideStepMs
		if steps < 1 {
			steps = 1
		}
		for i := 1; i <= steps; i++ {
			select {
			case <-done:
				o.finishGlide(id, done)
				return
			default:
			}
			t := float64(i) / float64(steps)
			e := 1 - (1-t)*(1-t)*(1-t) // easeOutCubic
			nx := sx + int(math.Round(float64(x-sx)*e))
			ny := sy + int(math.Round(float64(y-sy)*e))
			win.SetPosition(nx, ny)
			time.Sleep(glideStepMs * time.Millisecond)
		}
		win.SetPosition(x, y) // 精确落点
		o.finishGlide(id, done)
	}()
}

func (o *wailsOps) finishGlide(id string, done chan struct{}) {
	o.animMu.Lock()
	if o.animDone[id] == done { // 仍是本动画持有标记才清理（被新动画接管则不动）
		delete(o.animDone, id)
		delete(o.suppressMove, id)
	}
	o.animMu.Unlock()
}

// startDragSession 拖动/缩放手势采样（v3.1.0 实时挤开）：每 50ms 读窗口实时
// 几何交控制器 DragLiveTick。同窗口重复 Start 取旧起新；End 或窗口消失即退。
// 读窗口几何在锁外、goroutine 内进行，不与控制器锁叠加。探针实测（261119）：
// Frameless 手势的 Start 恒为 WindowStartMove（缩放也走它）、End 恒为
// WindowEndResize（wails 以左键状态启发式判定），故四事件全订阅、任一生效。
func (o *wailsOps) startDragSession(id string) {
	o.ctl.BeginDragSession() // v3.2.0：新手势重置让位预算
	o.animMu.Lock()
	if done, ok := o.dragSessions[id]; ok {
		close(done)
	}
	done := make(chan struct{})
	o.dragSessions[id] = done
	o.animMu.Unlock()

	go func() {
		ticker := time.NewTicker(dragTickMs * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				o.finishDragSession(id, done)
				return
			case <-ticker.C:
				win := o.lookup(id)
				if win == nil {
					o.finishDragSession(id, done)
					return
				}
				mx, my := win.Position()
				mw, mh := win.Size()
				o.ctl.DragLiveTick(id, mx, my, mw, mh)
			}
		}
	}()
}

// stopDragSession 手势结束（EndMove/EndResize 任一）：停当前会话。
func (o *wailsOps) stopDragSession(id string) {
	o.animMu.Lock()
	if done, ok := o.dragSessions[id]; ok {
		delete(o.dragSessions, id)
		close(done)
	}
	o.animMu.Unlock()
}

func (o *wailsOps) finishDragSession(id string, done chan struct{}) {
	o.animMu.Lock()
	if o.dragSessions[id] == done { // 仍是本会话持有标记才清理（被新会话接管则不动）
		delete(o.dragSessions, id)
	}
	o.animMu.Unlock()
}

func (o *wailsOps) Notify(title, body string) {
	// v1 简化：Wails v3 未接通知中心，落日志（上限提示等低频场景）
	log.Printf("[notify] %s: %s", title, body)
}

// EmitDoneChanged 留痕数据变更广播（v4.0.0）：记事簿窗口订阅重拉。
func (o *wailsOps) EmitDoneChanged() {
	o.app.Event.Emit("done:changed")
}

func (o *wailsOps) PrimaryScreen() (float32, float32) {
	return winutil.PrimaryScreenLogical()
}

// appRelDir exe 同目录下的应用子目录（data=数据 / picture=粘贴图片，v4.2.0）。
// go run / go test 时 exe 在 Go 工具链临时构建目录里，此时回退用工作目录，
// 使开发运行与正式运行共用项目内同一份数据。
func appRelDir(name string) string {
	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("无法确定可执行文件路径: %v", err)
	}
	exeDir := filepath.Dir(exe)
	if underGoBuildTmp(exeDir) {
		if wd, werr := os.Getwd(); werr == nil {
			return filepath.Join(wd, name)
		}
	}
	return filepath.Join(exeDir, name)
}

func configDir() string { return appRelDir("data") }

// userConfigDirSafe os.UserConfigDir 失败返回空串（quote.ResolveDBPath
// 空串回退默认 D 盘路径）。
func userConfigDirSafe() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return dir
}

func pictureDir() string { return appRelDir("picture") }

// cmdWorkDir cmd 窗口起始目录解析（v4.8.0）：设置值优先，空/不存在回退
// exe 同目录（go run 时为构建临时目录，同 picDir 先例）；解析失败可能为空，
// cmdwin 侧空串走系统默认目录。
func cmdWorkDir(st *store.Store) string {
	wd := st.Settings().CmdWorkDir
	if wd == "" {
		wd = updater.ExeDir()
	}
	if fi, err := os.Stat(wd); err != nil || !fi.IsDir() {
		wd = updater.ExeDir()
	}
	return wd
}

// underGoBuildTmp 判断目录是否位于系统临时目录下的 go-build* 内
// （go 工具链 go run / go test 的临时构建产物所在）。
func underGoBuildTmp(dir string) bool {
	tmp := os.TempDir()
	if tmp == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(tmp), filepath.Clean(dir))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	return strings.Contains(filepath.ToSlash(rel), "go-build")
}

// legacyConfigDir 旧版数据目录（v1 的 %APPDATA%\bugzia-notes）。
func legacyConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "bugzia-notes")
}

// migrateLegacyDataDir 一次性迁移入口：旧位置 = v1 的 %APPDATA%\bugzia-notes。
func migrateLegacyDataDir(newDir string) {
	migrateLegacyData(newDir, legacyConfigDir())
}

// migrateLegacyData 一次性迁移：旧位置有而新位置缺的 notes.json /
// settings.json 复制过来，随后清理旧目录（数据不再占 C 盘）。
// 幂等：新位置已有的文件以新为准；旧目录不存在则无事发生；清理失败
// 留待下次启动重试。
func migrateLegacyData(newDir, legacy string) {
	if legacy == "" || strings.EqualFold(filepath.Clean(legacy), filepath.Clean(newDir)) {
		return
	}
	if _, err := os.ReadDir(legacy); err != nil {
		return // 旧目录不存在/不可读，无事可做
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		log.Printf("[migrate] 创建数据目录失败: %v", err)
		return
	}
	for _, name := range []string{"notes.json", "settings.json"} {
		dst := filepath.Join(newDir, name)
		if _, err := os.Stat(dst); err == nil {
			continue // 新位置已有，以新为准
		}
		data, err := os.ReadFile(filepath.Join(legacy, name))
		if err != nil {
			continue // 旧位置也没有这份文件
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			log.Printf("[migrate] 写入 %s 失败: %v", dst, err)
			continue
		}
		log.Printf("[migrate] 已迁移 %s -> %s", filepath.Join(legacy, name), dst)
	}
	for _, name := range []string{"notes.json", "settings.json"} {
		if _, err := os.Stat(filepath.Join(newDir, name)); err != nil {
			continue // 新位置没有这份文件，不能删旧副本
		}
		if err := os.Remove(filepath.Join(legacy, name)); err != nil && !os.IsNotExist(err) {
			log.Printf("[migrate] 清理旧数据 %s 失败: %v", name, err)
			return
		}
	}
	// 仅当旧目录已空才会成功；残留杂物时留目录不动
	if err := os.Remove(legacy); err == nil {
		log.Printf("[migrate] 旧数据目录已删除: %s", legacy)
	}
}
