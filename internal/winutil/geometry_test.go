package winutil

import "testing"

// RectFullyOffscreen：窗口矩形与虚拟屏无交集才判真（整数像素语义，
// v5.0.1 同款判据）。边缘贴齐/部分出屏合法均不算完全屏外；vsOK=false
// （非 Windows/破碎返回值）静默放行。
func TestRectFullyOffscreen(t *testing.T) {
	// 虚拟屏：0,0 起 1920x1080
	cases := []struct {
		name          string
		x, y, w, h    int
		vsX, vsY      int
		vsW, vsH      int
		vsOK          bool
		wantOffscreen bool
	}{
		{"屏内", 100, 100, 360, 260, 0, 0, 1920, 1080, true, false},
		{"部分出屏合法", -200, 100, 360, 260, 0, 0, 1920, 1080, true, false},
		{"右缘贴齐不算出屏", 1560, 100, 360, 260, 0, 0, 1920, 1080, true, false},
		{"完全在右侧屏外", 2000, 100, 360, 260, 0, 0, 1920, 1080, true, true},
		{"系统停靠位", -21333, -21333, 360, 260, 0, 0, 1920, 1080, true, true},
		{"负坐标虚拟屏内", -100, -100, 360, 260, -1920, -200, 3840, 1480, true, false},
		{"vsOK=false放行", -21333, -21333, 360, 260, 0, 0, 0, 0, false, false},
		{"宽为0防御放行", -21333, -21333, 0, 260, 0, 0, 1920, 1080, true, false},
	}
	for _, c := range cases {
		got := RectFullyOffscreen(c.x, c.y, c.w, c.h, c.vsX, c.vsY, c.vsW, c.vsH, c.vsOK)
		if got != c.wantOffscreen {
			t.Fatalf("%s: want %v, got %v", c.name, c.wantOffscreen, got)
		}
	}
}
