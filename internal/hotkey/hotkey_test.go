package hotkey

import (
	"testing"

	"bugzia-notes/internal/model"
)

func TestParseComboBasics(t *testing.T) {
	cases := map[string]Combo{
		"alt+n":         {Mod: 0x1, VK: 0x4E},
		"alt+shift+c":   {Mod: 0x5, VK: 0x43},
		"ctrl+alt+z":    {Mod: 0x3, VK: 0x5A},
		"ctrl+shift+f5": {Mod: 0x6, VK: 0x74},
	}
	for in, want := range cases {
		got, err := ParseCombo(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got != want {
			t.Fatalf("%s: got %+v want %+v", in, got, want)
		}
	}
}

func TestParseComboErrors(t *testing.T) {
	for _, in := range []string{"", "n", "alt", "alt+", "foo+n", "alt+delete"} {
		if _, err := ParseCombo(in); err == nil {
			t.Fatalf("%q 应解析失败", in)
		}
	}
}

func TestFormatComboRoundTrip(t *testing.T) {
	for _, in := range []string{"alt+n", "alt+shift+c", "ctrl+alt+z", "shift+f12"} {
		c, err := ParseCombo(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := FormatCombo(c); got != in {
			t.Fatalf("回显不一致: %s -> %s", in, got)
		}
	}
}

func TestParseAllDefaultKeys(t *testing.T) {
	binds, err := ParseAll(model.DefaultSettings().Hotkeys)
	if err != nil {
		t.Fatalf("默认十二键应解析成功: %v", err)
	}
	if len(binds) != 12 {
		t.Fatalf("应注册 12 键: %d", len(binds))
	}
	for _, id := range []int{IDToggle, IDMain, IDKill, IDAux1, IDAux2, IDAux3, IDAux4, IDAux5, IDMotto, IDCmd, IDKnowledge, IDMottoArea} {
		if _, ok := binds[id]; !ok {
			t.Fatalf("id %d 缺失", id)
		}
	}
}

func TestParseAllDetectsDuplicateAcrossAux(t *testing.T) {
	h := model.DefaultSettings().Hotkeys
	h.Aux3 = h.Toggle // 与便签集合切换撞键
	if _, err := ParseAll(h); err == nil {
		t.Fatal("跨组重复键位应报错")
	}
}

func TestParseAllEmptyMeansDisabled(t *testing.T) {
	h := model.DefaultSettings().Hotkeys
	h.Main, h.Aux1, h.Aux2, h.Aux3, h.Aux4, h.Aux5, h.Motto, h.Cmd, h.Knowledge, h.MottoArea = "", "", "", "", "", "", "", "", "", ""
	binds, err := ParseAll(h)
	if err != nil || len(binds) != 2 {
		t.Fatalf("留空应等于禁用（不注册）: %v %v", binds, err)
	}
}

func TestLabelCoversEightKeys(t *testing.T) {
	want := map[int]string{
		IDToggle: "便签集合切换", IDMain: "新建便签", IDKill: "销毁当前",
		IDAux1: "辅助便签 1", IDAux2: "辅助便签 2", IDAux3: "辅助便签 3",
		IDAux4: "辅助便签 4", IDAux5: "辅助便签 5",
	}
	for id, w := range want {
		if got := Label(id); got != w {
			t.Fatalf("Label(%d) = %q, want %q", id, got, w)
		}
	}
}

// 九号键：语录面板 alt+0 解析（v4.4.0）。
func TestParseAllNineKeys(t *testing.T) {
	hs := model.HotkeySettings{
		Toggle: "alt+n", Main: "alt+c", DestroyCurrent: "alt+z",
		Aux1: "alt+1", Aux2: "alt+2", Aux3: "alt+3", Aux4: "alt+4", Aux5: "alt+5",
		Motto: "alt+0",
	}
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := binds[IDMotto]
	if !ok {
		t.Fatal("motto 键未解析")
	}
	if c.VK != 0x30 || c.Mod != modAlt {
		t.Fatalf("alt+0 应为 MOD_ALT+VK_0, 实际 mod=%#x vk=%#x", c.Mod, c.VK)
	}
}

// 九键跨键查重覆盖 motto。
func TestParseAllMottoDuplicate(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n", Motto: "alt+n"}
	if _, err := ParseAll(hs); err == nil {
		t.Fatal("motto 与 toggle 键位重复应报错")
	}
}

// motto 留空 = 禁用，不进 binds。
func TestParseAllMottoEmptyDisabled(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n"}
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := binds[IDMotto]; ok {
		t.Fatal("motto 留空应禁用")
	}
}

func TestLabelMotto(t *testing.T) {
	if got := Label(IDMotto); got != "语录面板" {
		t.Fatalf("Label(IDMotto) 应为 语录面板, 实际 %q", got)
	}
}

// 十号键：cmd 窗口（v4.8.0）——解析进绑定表、留空禁用、跨键查重、Label。
func TestParseAllCmdKey(t *testing.T) {
	hs := model.DefaultSettings().Hotkeys // cmd=alt+1、aux1=alt+2，无冲突
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatalf("默认十键应解析通过: %v", err)
	}
	c, ok := binds[IDCmd]
	if !ok {
		t.Fatal("默认 cmd 键应在绑定表")
	}
	if c.VK != 0x31 || c.Mod != modAlt {
		t.Fatalf("alt+1 应为 MOD_ALT+VK_1, 实际 mod=%#x vk=%#x", c.Mod, c.VK)
	}

	hs.Cmd = ""
	binds, err = ParseAll(hs)
	if err != nil {
		t.Fatalf("cmd 留空=禁用应通过: %v", err)
	}
	if _, ok := binds[IDCmd]; ok {
		t.Fatal("cmd 留空不应出现在绑定表")
	}

	hs.Cmd = "alt+3" // 与 aux2=alt+3 冲突
	if _, err := ParseAll(hs); err == nil {
		t.Fatal("cmd 与 aux2 键位重复应报错")
	}

	if got := Label(IDCmd); got != "cmd 窗口" {
		t.Fatalf("Label(IDCmd) 应为 cmd 窗口, 实际 %q", got)
	}
}

// 十一号键：知识卡片 alt+9 解析（v5.1.0）。
func TestParseAllElevenKeys(t *testing.T) {
	hs := model.HotkeySettings{
		Toggle: "alt+n", Main: "alt+c", DestroyCurrent: "alt+z",
		Aux1: "alt+2", Aux2: "alt+3", Aux3: "alt+4", Aux4: "alt+5", Aux5: "alt+6",
		Motto: "alt+0", Cmd: "alt+1", Knowledge: "alt+9",
	}
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := binds[IDKnowledge]
	if !ok {
		t.Fatal("knowledge 键未解析")
	}
	if c.VK != 0x39 || c.Mod != modAlt {
		t.Fatalf("alt+9 应为 MOD_ALT+VK_9, 实际 mod=%#x vk=%#x", c.Mod, c.VK)
	}
}

// 十一键跨键查重覆盖 knowledge。
func TestParseAllKnowledgeDuplicate(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n", Knowledge: "alt+n"}
	if _, err := ParseAll(hs); err == nil {
		t.Fatal("knowledge 与 toggle 键位重复应报错")
	}
}

// knowledge 留空 = 禁用，不进 binds。
func TestParseAllKnowledgeEmptyDisabled(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n"}
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := binds[IDKnowledge]; ok {
		t.Fatal("knowledge 留空应禁用")
	}
}

func TestLabelKnowledge(t *testing.T) {
	if got := Label(IDKnowledge); got != "知识卡片" {
		t.Fatalf("Label(IDKnowledge) 应为 知识卡片, 实际 %q", got)
	}
}

// 十二号键默认解析：motto_area = alt+shift+0（MOD_ALT|MOD_SHIFT + VK_0）。
func TestParseAllMottoAreaKey(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n", MottoArea: "alt+shift+0"}
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := binds[IDMottoArea]
	if !ok {
		t.Fatal("motto_area 键未解析")
	}
	if c.VK != 0x30 || c.Mod != modAlt|modShift {
		t.Fatalf("alt+shift+0 应为 MOD_ALT|MOD_SHIFT+VK_0, 实际 mod=%#x vk=%#x", c.Mod, c.VK)
	}
}

// motto_area 跨键查重（与同组合的既有键冲突报错）。
func TestParseAllMottoAreaDuplicate(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n", MottoArea: "alt+n"}
	if _, err := ParseAll(hs); err == nil {
		t.Fatal("motto_area 与 toggle 键位重复应报错")
	}
}

// motto_area 留空 = 禁用，不进 binds。
func TestParseAllMottoAreaEmptyDisabled(t *testing.T) {
	hs := model.HotkeySettings{Toggle: "alt+n"}
	binds, err := ParseAll(hs)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := binds[IDMottoArea]; ok {
		t.Fatal("motto_area 留空应禁用")
	}
}

func TestLabelMottoArea(t *testing.T) {
	if got := Label(IDMottoArea); got != "语录区切换" {
		t.Fatalf("Label(IDMottoArea) 应为 语录区切换, 实际 %q", got)
	}
}
