//go:build windows

package cmdwin

import (
	"log"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	pEnumWindows         = user32.NewProc("EnumWindows")
	pGetClassNameW       = user32.NewProc("GetClassNameW")
	pGetWindowTextW      = user32.NewProc("GetWindowTextW")
	pIsWindow            = user32.NewProc("IsWindow")
	pGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	pPostMessageW        = user32.NewProc("PostMessageW")
	pSwitchToThisWindow  = user32.NewProc("SwitchToThisWindow")
	shell32              = syscall.NewLazyDLL("shell32.dll")
	pShellExecuteW       = shell32.NewProc("ShellExecuteW")
)

const (
	clsWT        = "CASCADIA_HOSTING_WINDOW_CLASS" // Windows Terminal 顶层窗口类
	wmSysCommand = 0x0112
	scMinimize   = 0xF020
	spawnWait    = 4 * time.Second // WT 冷启动上限
	pollStep     = 150 * time.Millisecond
)

// toggleMu 连按保护：TryLock 抢不到 = 拉起轮询进行中，本次按键忽略（防双开）。
var toggleMu sync.Mutex

// Toggle cmd 窗口召唤/隐藏入口（main 侧 goroutine 调用——拉起轮询最长 4s，
// 不得阻塞主线程；Win32 API 调用无线程亲和约束。dataDir=状态文件目录，
// workdir=起始目录，空=系统默认目录）。
func Toggle(dataDir, workdir string) {
	if !toggleMu.TryLock() {
		return
	}
	defer toggleMu.Unlock()

	hwnd := LoadHWND(dataDir)
	if hwnd != 0 && !isWindow(hwnd) {
		hwnd = 0 // 用户关窗 / 跨系统重启，句柄失效
	}
	if hwnd == 0 {
		hwnd = findByTitleMarker() // 兜底：标题含标记即认回
	}
	switch Decide(hwnd != 0, hwnd != 0 && getForegroundWindow() == hwnd) {
	case ActSpawn:
		spawn(dataDir, workdir)
	case ActMinimize:
		postMessage(hwnd, wmSysCommand, scMinimize, 0) // 前台 → 最小化隐藏（会话保留）
	case ActRaise:
		switchToThisWindow(hwnd, true) // 非前台 → 还原/提前台聚焦
	}
}

// spawn ShellExecuteW 拉起 cmd /k title bz-cmd 并轮询差分抓新 WT 窗口
//（优先标题标记命中；全程无标记命中且新窗口恰一个也在超时后认领）。
// 抓不到不记句柄，下次 toggle 走标题兜底或重拉。
func spawn(dataDir, workdir string) {
	before := enumWTWindows()
	dirPtr := uintptr(0)
	if workdir != "" {
		if p, err := syscall.UTF16PtrFromString(workdir); err == nil {
			dirPtr = uintptr(unsafe.Pointer(p))
		}
	}
	ret, _, _ := pShellExecuteW.Call(0,
		uintptr(unsafe.Pointer(utf16("open"))),
		uintptr(unsafe.Pointer(utf16("cmd.exe"))),
		uintptr(unsafe.Pointer(utf16("/k title "+TitleMarker))),
		dirPtr, 1)
	if ret <= 32 {
		log.Printf("[cmdwin] ShellExecuteW 拉起失败 ret=0x%X（目录无效或被拦截）", ret)
	}
	deadline := time.Now().Add(spawnWait)
	var newOnes []uintptr
	for time.Now().Before(deadline) {
		time.Sleep(pollStep)
		now := enumWTWindows()
		newOnes = newOnes[:0]
		for h := range now {
			if !before[h] {
				newOnes = append(newOnes, h)
			}
		}
		for _, h := range newOnes {
			if MatchesTitle(windowTitle(h)) {
				if err := SaveHWND(dataDir, h); err != nil {
					log.Println("[cmdwin] 句柄落盘失败:", err)
				}
				log.Printf("[cmdwin] 已拉起并锁定窗口 0x%X", h)
				return
			}
		}
	}
	if len(newOnes) == 1 {
		if err := SaveHWND(dataDir, newOnes[0]); err != nil {
			log.Println("[cmdwin] 句柄落盘失败:", err)
		}
		log.Printf("[cmdwin] 已拉起（无标记命中，按唯一新窗口认领 0x%X）", newOnes[0])
		return
	}
	log.Println("[cmdwin] 拉起后未捕获窗口句柄（下次 toggle 走标题兜底）")
}

func enumWTWindows() map[uintptr]bool {
	out := map[uintptr]bool{}
	cb := syscall.NewCallback(func(h, lp uintptr) uintptr {
		cls := make([]uint16, 256)
		pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&cls[0])), 256)
		if syscall.UTF16ToString(cls) != clsWT {
			return 1
		}
		out[h] = true
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return out
}

// findByTitleMarker 枚举顶层窗口按标题包含标记认回（回调返回 0 终止枚举）。
func findByTitleMarker() uintptr {
	var found uintptr
	cb := syscall.NewCallback(func(h, lp uintptr) uintptr {
		if MatchesTitle(windowTitle(h)) {
			found = h
			return 0
		}
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return found
}

func windowTitle(h uintptr) string {
	buf := make([]uint16, 512)
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), 512)
	return syscall.UTF16ToString(buf)
}

func isWindow(h uintptr) bool {
	v, _, _ := pIsWindow.Call(h)
	return v != 0
}

func getForegroundWindow() uintptr {
	v, _, _ := pGetForegroundWindow.Call()
	return v
}

func postMessage(h uintptr, msg, wp, lp uintptr) {
	pPostMessageW.Call(h, msg, wp, lp)
}

func switchToThisWindow(h uintptr, altTab bool) {
	flag := uintptr(0)
	if altTab {
		flag = 1
	}
	pSwitchToThisWindow.Call(h, flag)
}

func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}
