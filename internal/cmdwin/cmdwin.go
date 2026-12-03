// Package cmdwin alt+1 召唤/隐藏一个 Windows Terminal cmd 窗口（v4.8.0）。
// 交互语义（设计 §3）：窗口不存在 → ShellExecuteW 拉起 cmd /k title bz-cmd；
// 存在且非前台 → SwitchToThisWindow 还原/提前台聚焦（pi 会话保留）；
// 存在且是前台 → WM_SYSCOMMAND SC_MINIMIZE 最小化隐藏。
// 本机探针实证：直控 API（ShowWindow/SetWindowPos）被 UIPI 拒（生产进程
// Medium vs WT 窗口 High），消息通路不受影响；UAC 开关两世界均工作。
package cmdwin

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// TitleMarker 拉起的 cmd 窗口标题标记（cmd /k title 设置；实测窗口标题形如
// 「管理员:  bz-cmd」含提权前缀，必须包含匹配）。pi 改写控制台标题时兜底
// 匹配失效，主路径（句柄）不受影响。
const TitleMarker = "bz-cmd"

// stateFileName 句柄状态文件（会话级有效值，跨系统重启必失效由 IsWindow 兜底）。
const stateFileName = "cmdwin.json"

// Action toggle 判定结果。
type Action int

const (
	ActSpawn    Action = iota // 窗口不存在：拉起新实例
	ActRaise                  // 窗口存在且非前台：还原/提前台
	ActMinimize               // 窗口存在且是前台：最小化隐藏
)

// Decide 纯判定：found=窗口句柄有效；foreground=该窗口是前台窗口。
func Decide(found, foreground bool) Action {
	switch {
	case !found:
		return ActSpawn
	case foreground:
		return ActMinimize
	default:
		return ActRaise
	}
}

// MatchesTitle 标题兜底匹配（包含标记即认回）。
func MatchesTitle(title string) bool {
	return strings.Contains(title, TitleMarker)
}

type stateFile struct {
	HWND uintptr `json:"hwnd"`
}

// LoadHWND 读句柄状态文件。文件缺失/损坏/零值 → 0（视为窗口不存在）。
func LoadHWND(dataDir string) uintptr {
	data, err := os.ReadFile(filepath.Join(dataDir, stateFileName))
	if err != nil {
		return 0
	}
	var f stateFile
	if json.Unmarshal(data, &f) != nil {
		log.Println("[cmdwin] 状态文件损坏，忽略")
		return 0
	}
	return f.HWND
}

// SaveHWND tmp/rename 原子写句柄状态文件（同 store.atomicWrite 模式，Go 的
// os.Rename 在 Windows 上可覆盖已存在文件）。
func SaveHWND(dataDir string, hwnd uintptr) error {
	data, err := json.Marshal(stateFile{HWND: hwnd})
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, stateFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
