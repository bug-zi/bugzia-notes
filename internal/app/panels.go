// panels.go 常驻面板窗口：语录（v4.4.0）/ 知识卡片（v5.1.0）/ 便签设置
//（v4.7.0）三面板 + 共享骨架（几何持久化 tracker、置顶面板建窗、面板事件推送）。
package app

import (
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"bugzia-notes/internal/model"
	"bugzia-notes/internal/settingsui"
	"bugzia-notes/internal/store"
	"bugzia-notes/internal/winutil"
	"bugzia-notes/internal/wm"
)

// ── 共享骨架 ─────────────────────────────────────────────────────

// panelGeomTracker 面板几何捕获与持久化（v5.3.0）：WindowDidMove/WindowDidResize
// 更新内存，800ms 无新变化才写 settings.json（拖动过程不刷盘）。读改写
// SaveSettingsNow 与设置窗口并发为最后写者胜，同 ApplyMottoStyle 模式。
// 语录/知识卡片各一份实例，apply 落到各自 Settings 字段。
type panelGeomTracker struct {
	mu         sync.Mutex
	x, y, w, h int
	timer      *time.Timer
	st         *store.Store
	apply      func(s *model.Settings, g model.PanelGeom)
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

// panelGeomAccess 面板几何的 settings.json 字段映射（读恢复值 + 写防抖落盘），
// 语录 → MottoPanel、知识卡片 → KnowledgePanel 各配一份。
type panelGeomAccess struct {
	get func(s *model.Settings) model.PanelGeom
	set func(s *model.Settings, g model.PanelGeom)
}

// createTopPanelWindow 置顶面板建窗公共骨架（语录/知识卡片同构，2026-12-30
// 重构提取）：无边框透明 + 默认尺寸；有持久化几何则恢复（clamp + 屏外守卫），
// 无则主屏居中；WindowDidMove/Resize 经 800ms 防抖 tracker 回写；建成即
// Show+Focus。首屏数据由前端页面 load 拉取——建窗后立即 EmitEvent 会在
// webview 就绪前丢失（同便签 hydrate 时序教训）；此后每次召唤由各 toggle 推送。
func createTopPanelWindow(app *application.App, st *store.Store, name, title, url string, defW, defH int, geom panelGeomAccess) *application.WebviewWindow {
	opts := application.WebviewWindowOptions{
		Name:            name,
		Title:           title,
		URL:             url,
		Width:           defW,
		Height:          defH,
		Frameless:       true,
		BackgroundType:  application.BackgroundTypeTransparent,
		DevToolsEnabled: true,
		// 无持久化几何时不给 X/Y：默认 WindowCentered 主屏居中
	}
	cur := st.Settings()
	if g := panelRestoreGeom(geom.get(&cur), defW, defH); g.W > 0 {
		opts.Width, opts.Height = g.W, g.H
		opts.X, opts.Y = g.X, g.Y
		opts.InitialPosition = application.WindowXY
	}
	win := app.Window.NewWithOptions(opts)
	win.SetAlwaysOnTop(true)
	track := newPanelGeomTracker(st, geom.set)
	trackWin := func(*application.WindowEvent) {
		x, y := win.Position()
		w, h := win.Size()
		track.track(x, y, w, h)
	}
	win.OnWindowEvent(events.Common.WindowDidMove, trackWin)
	win.OnWindowEvent(events.Common.WindowDidResize, trackWin)
	win.Show()
	win.Focus()
	return win
}

// emitToPanel 异步向指定面板窗口发事件（InvokeAsync 回 wails 主线程；窗口
// 不存在静默跳过）。读库 goroutine 完成后由此回发，样式推送也走此入口。
func emitToPanel(app *application.App, name, event string, payload any) {
	application.InvokeAsync(func() {
		if w := lookupWindow(app, name); w != nil {
			w.EmitEvent(event, payload)
		}
	})
}

// ── 语录面板（v4.4.0）────────────────────────────────────────────

// mottoArea 语录面板当前显示区（v5.2.0，v5.4.0 起召唤默认改为 draft）：
// main 侧权威，进程内不落盘。alt+0/托盘「语录」召唤固定 draft；alt+shift+0
// 召唤路径固定 draft、可见切换路径翻转。hydrate 载荷带 area，前端以载荷为准。
var mottoArea = "settled"

// hydrateMotto 按区读库并推 motto:hydrate（goroutine 读 + InvokeAsync 回主
// 线程发事件，同旧 toggleMotto 读库路径；busy_timeout 最坏 2s 不卡主线程）。
func hydrateMotto(app *application.App, svc *settingsui.Service, area string) {
	go func() {
		payload := svc.ListMottos(area)
		emitToPanel(app, "motto", "motto:hydrate", payload)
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
// 持久化几何，拖动/缩放经 tracker 防抖回写）。骨架见 createTopPanelWindow。
func createMottoWindow(app *application.App, st *store.Store) {
	createTopPanelWindow(app, st, "motto", "bugzia-notes 语录", "/motto.html", 360, 260,
		panelGeomAccess{
			get: func(s *model.Settings) model.PanelGeom { return s.MottoPanel },
			set: func(s *model.Settings, g model.PanelGeom) { s.MottoPanel = g },
		})
}

// ── 知识卡片面板（v5.1.0）────────────────────────────────────────

// refreshKnowledge 读知识库列表并推 knowledge:hydrate（goroutine 读 +
// InvokeAsync 回主线程发事件，busy_timeout 最坏 2s 不卡主线程，前端重洗牌）。
func refreshKnowledge(app *application.App, svc *settingsui.Service) {
	go func() {
		payload := svc.ListKnowledgeCards()
		emitToPanel(app, "knowledge", "knowledge:hydrate", payload)
	}()
}

// toggleKnowledge 知识卡片面板召唤/收起（快捷键 alt+9 与托盘「知识卡片」
// 同一入口）：窗口不存在 → 建窗（置顶，持久化几何或默认居中；首屏数据由
// 前端 load 拉取）；隐藏 → 读列表后 Show+Focus 并推 knowledge:hydrate（重新
// 读库，前端重洗牌）；可见 → Hide。读库走 goroutine（refreshKnowledge 内部
// 处理，不能卡主线程）。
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
	refreshKnowledge(app, svc)
}

// createKnowledgeWindow 建知识卡片面板窗口（便签风格：无边框透明圆角，默认
// 420x560 恒置顶；v5.3.0 起尺寸+位置读 settings.json 持久化几何，拖动/缩放
// 经 tracker 防抖回写，同语录面板）。骨架见 createTopPanelWindow。
func createKnowledgeWindow(app *application.App, st *store.Store) {
	createTopPanelWindow(app, st, "knowledge", "bugzia-notes 知识卡片", "/knowledge.html", 420, 560,
		panelGeomAccess{
			get: func(s *model.Settings) model.PanelGeom { return s.KnowledgePanel },
			set: func(s *model.Settings, g model.PanelGeom) { s.KnowledgePanel = g },
		})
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
// 有位置记忆则记忆优先（拖过就跟人走，不再跟便签）。建窗骨架与语录/知识卡片
// 不同构（进程内位置记忆、首开跟便签、无几何持久化），不共用 createTopPanelWindow。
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
