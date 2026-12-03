package cmdwin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDecide(t *testing.T) {
	if Decide(false, false) != ActSpawn {
		t.Fatal("窗口不存在应拉起")
	}
	if Decide(true, false) != ActRaise {
		t.Fatal("存在且非前台应提前台")
	}
	if Decide(true, true) != ActMinimize {
		t.Fatal("存在且是前台应最小化")
	}
}

func TestMatchesTitle(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		{"管理员:  bz-cmd", true}, // 实测提权形态（含双空格）
		{"bz-cmd", true},        // 无提权前缀
		{"管理员:  bz-cmd 后缀", true},
		{"π - Garden", false}, // 用户自己的 WT 窗口
		{"管理员:  bz-cmdX", true},
		{"", false},
	}
	for _, c := range cases {
		if got := MatchesTitle(c.title); got != c.want {
			t.Fatalf("MatchesTitle(%q) = %v, want %v", c.title, got, c.want)
		}
	}
}

func TestStateFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got := LoadHWND(dir); got != 0 {
		t.Fatalf("无状态文件应为 0, 实际 %d", got)
	}
	if err := SaveHWND(dir, 0x1234); err != nil {
		t.Fatal(err)
	}
	if got := LoadHWND(dir); got != 0x1234 {
		t.Fatalf("round-trip 应保持句柄, 实际 %d", got)
	}
	// 损坏回退 0
	if err := os.WriteFile(filepath.Join(dir, stateFileName), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadHWND(dir); got != 0 {
		t.Fatalf("损坏状态文件应回退 0, 实际 %d", got)
	}
	if err := SaveHWND(dir, 0); err != nil {
		t.Fatal(err)
	}
	if got := LoadHWND(dir); got != 0 {
		t.Fatalf("存 0 应读回 0, 实际 %d", got)
	}
}
