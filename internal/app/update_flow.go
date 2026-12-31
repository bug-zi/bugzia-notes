// update_flow.go 应用自更新流程：检查（24h 节流）→ 弹框 → 下载 →
// 替换脚本 → 重启。spec: docs/project/全局/2026-11-18-github-release-auto-update-design.md
package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"bugzia-notes/internal/updater"
)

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
