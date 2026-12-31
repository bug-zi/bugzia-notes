// run.go 应用装配主线（原根 main() 逐语句迁入，2026-12-30 目录归类）：
// 单实例检查 → 存储/图片 GC → 控制器与服务 → 应用与托盘 → 快捷键 → 便签
// 恢复 → 更新检查 → 主循环 → 退出清理。根 main.go 是入口壳，只把 embed
// 资产传进来。
package app

import (
	"embed"
	"log"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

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
	"bugzia-notes/internal/wm"
)

// Run 装配并运行应用直到退出（log.Fatalf 直杀进程，与原 main 行为一致）。
func Run(assets embed.FS) {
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
	svc.SetEmitMottoStyle(func(ms model.MottoStyle) { emitToPanel(app, "motto", "motto:style", ms) })
	svc.SetEmitKnowledgeStyle(func(ks model.KnowledgeStyle) { emitToPanel(app, "knowledge", "knowledge:style", ks) })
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
