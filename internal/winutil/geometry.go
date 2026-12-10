package winutil

// RectFullyOffscreen 窗口矩形与虚拟屏是否完全无交集（整数像素语义；
// v5.0.1 屏外守卫同款判据，纯函数无 Win32 依赖）：右/下缘恰好贴齐屏幕缘
// 仍算有交集（完整一列/行可见），不算完全屏外；vsOK=false（非 Windows 或
// 虚拟屏查询破碎）静默放行返回 false。w/h 非正值视为无效也放行（防御）。
func RectFullyOffscreen(x, y, w, h, vsX, vsY, vsW, vsH int, vsOK bool) bool {
	if !vsOK || w <= 0 || h <= 0 || vsW <= 0 || vsH <= 0 {
		return false
	}
	return x+w <= vsX || x >= vsX+vsW || y+h <= vsY || y >= vsY+vsH
}
