// tray_windows.go 托盘菜单与单例文档窗口（设置/回收站/更新日志/记事簿）。
package app

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"bugzia-notes/internal/settingsui"
	"bugzia-notes/internal/store"
)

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

// lookupWindow 按窗口 Name 取已注册窗口（不存在返回 nil）。
func lookupWindow(app *application.App, name string) *application.WebviewWindow {
	w, ok := app.Window.GetByName(name)
	if !ok {
		return nil
	}
	wv, _ := w.(*application.WebviewWindow)
	return wv
}

// openDocWindow 单例文档窗口公共骨架（设置/回收站/更新日志/记事簿同构，
// 2026-12-30 重构提取）：已存在则 Show+Focus 避免叠开多份；否则按参数新建。
func openDocWindow(app *application.App, name, title, url string, w, h int) {
	if win := lookupWindow(app, name); win != nil {
		win.Show()
		win.Focus()
		return
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:            name,
		Title:           title,
		URL:             url,
		Width:           w,
		Height:          h,
		DevToolsEnabled: true,
	})
}

// openSettings 打开设置窗口。
func openSettings(app *application.App) {
	openDocWindow(app, "settings", "bugzia-notes 设置", "/", 480, 720)
}

// openTrash 打开回收站窗口。
func openTrash(app *application.App) {
	openDocWindow(app, "trash", "bugzia-notes 回收站", "/trash.html", 420, 520)
}

// openChangelog 打开更新日志窗口。
func openChangelog(app *application.App) {
	openDocWindow(app, "changelog", "bugzia-notes 更新日志", "/changelog.html", 460, 600)
}

// openLogbook 打开记事簿窗口（v4.0.0）。
func openLogbook(app *application.App) {
	openDocWindow(app, "logbook", "bugzia-notes 记事簿", "/logbook.html", 460, 560)
}
