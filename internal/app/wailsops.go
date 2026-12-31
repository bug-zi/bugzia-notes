// wailsops.go WindowOps 接口的 Wails 实现：便签窗口创建/层级/hydrate 推送、
// 弹开动画（GlideNote）与拖动手势采样会话。wm 包不 import wails，经本实现
// 反向操作窗口（依赖倒置边界，测试用内存替身）。
package app

import (
	"log"
	"math"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"bugzia-notes/internal/model"
	"bugzia-notes/internal/winutil"
	"bugzia-notes/internal/wm"
)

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
