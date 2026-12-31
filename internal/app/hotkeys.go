// hotkeys.go 全局快捷键：热键分派表与（重）注册。
package app

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"bugzia-notes/internal/hotkey"
	"bugzia-notes/internal/model"
	"bugzia-notes/internal/wm"
)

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
