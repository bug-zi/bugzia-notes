// note_events.go 便签/面板前端事件 → 控制器接线（所有载荷带 id，控制器只认自己的）。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"bugzia-notes/internal/settingsui"
	"bugzia-notes/internal/store"
	"bugzia-notes/internal/wm"
)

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
