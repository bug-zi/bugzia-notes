// bugzia-notes —— 独立桌面便签应用（Go + Wails v3）。
// 设计：docs/project/全局/archive/2026-11-16-bugzia-notes-app-design.md
//
// 入口壳：只持有 embed 资产并启动应用。装配主线与其余桌面层代码在
// internal/app（run.go 装配 / panels.go 三面板 / hotkeys.go 快捷键 /
// tray_windows.go 托盘与文档窗口 / note_events.go 事件接线 / wailsops.go
// WindowOps 实现 / update_flow.go 更新 / assets.go 图标与图片路由 /
// paths.go 目录与迁移）；领域层在 internal/wm·store·model。
package main

import (
	"embed"

	"bugzia-notes/internal/app"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	app.Run(assets)
}
