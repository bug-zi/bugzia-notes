package settingsui

import (
	"strings"
	"testing"

	"bugzia-notes/internal/model"
	"bugzia-notes/internal/store"
	"bugzia-notes/internal/wm"
)

// ApplyMottoStyle：clamp 后落盘并触发回调（回调收到 clamp 后值）。
func TestApplyMottoStyleClampsSavesEmits(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewService(st, nil, nil, nil, "", "", "", "")
	var got model.MottoStyle
	s.SetEmitMottoStyle(func(ms model.MottoStyle) { got = ms })
	if err := s.ApplyMottoStyle(model.MottoStyle{BgR: 300, BgG: -5, BgB: 88, BgAlpha: 2}); err != nil {
		t.Fatal(err)
	}
	cur := s.GetSettings().MottoStyle
	if cur.BgR != 255 || cur.BgG != 0 || cur.BgB != 88 || cur.BgAlpha != 1 {
		t.Fatalf("clamp 结果不符: %+v", cur)
	}
	if got != cur {
		t.Fatalf("回调应收到 clamp 后值: %+v vs %+v", got, cur)
	}
}

// ApplyMottoStyle：回调 nil（未注入）不 panic，落盘照常。
func TestApplyMottoStyleNilCallbackNoPanic(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewService(st, nil, nil, nil, "", "", "", "")
	if err := s.ApplyMottoStyle(model.DefaultMottoStyle()); err != nil {
		t.Fatal(err)
	}
}

// ApplyKnowledgeStyle：clamp 后落盘并触发回调（回调收到 clamp 后值，v5.1.0）。
func TestApplyKnowledgeStyleClampsSavesEmits(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewService(st, nil, nil, nil, "", "", "", "")
	var got model.KnowledgeStyle
	s.SetEmitKnowledgeStyle(func(ks model.KnowledgeStyle) { got = ks })
	if err := s.ApplyKnowledgeStyle(model.KnowledgeStyle{BgR: 300, BgG: -5, BgB: 88, BgAlpha: 2}); err != nil {
		t.Fatal(err)
	}
	cur := s.GetSettings().KnowledgeStyle
	if cur.BgR != 255 || cur.BgG != 0 || cur.BgB != 88 || cur.BgAlpha != 1 {
		t.Fatalf("clamp 结果不符: %+v", cur)
	}
	if got != cur {
		t.Fatalf("回调应收到 clamp 后值: %+v vs %+v", got, cur)
	}
}

// SetCmdWorkDir：保存 + TrimSpace + GetSettings 回读（v4.8.0）。
func TestSetCmdWorkDir(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewService(st, nil, nil, nil, "", "", "", "")
	if err := s.SetCmdWorkDir("  D:\\x  "); err != nil {
		t.Fatal(err)
	}
	if got := s.GetSettings().CmdWorkDir; got != `D:\x` {
		t.Fatalf("应 TrimSpace 保存, 实际 %q", got)
	}
	if err := s.SetCmdWorkDir(""); err != nil {
		t.Fatal(err)
	}
	if got := s.GetSettings().CmdWorkDir; got != "" {
		t.Fatalf("空串应保持空, 实际 %q", got)
	}
}

// noopOps WindowOps 空实现（GetStylePanel 只走 AllRecords，不触碰窗口系统）。
type noopOps struct{}

func (noopOps) CreateNoteWindow(model.NoteRecord, int, int, int, int, bool) {}
func (noopOps) Hydrate(string, model.NoteRecord, model.NoteStyle)           {}
func (noopOps) RequestDestroyConfirm(string)                                {}
func (noopOps) SetPinned(string, bool)                                      {}
func (noopOps) SetFixed(string, bool)                                       {}
func (noopOps) ShowNote(string)                                             {}
func (noopOps) HideNote(string)                                             {}
func (noopOps) CloseNote(string)                                            {}
func (noopOps) FocusNote(string)                                            {}
func (noopOps) GlideNote(string, int, int, int, int)                        {}
func (noopOps) Notify(string, string)                                       {}
func (noopOps) EmitDoneChanged()                                            {}
func (noopOps) PrimaryScreen() (float32, float32)                           { return 1920, 1080 }
func (noopOps) VirtualScreen() (int, int, int, int, bool)                   { return 0, 0, 0, 0, false }

func newPanelService(t *testing.T) (*Service, *wm.Controller) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	ctl := wm.NewController(noopOps{}, st)
	return NewService(st, ctl, nil, nil, "", "", "", ""), ctl
}

func TestGetStylePanel(t *testing.T) {
	svc, ctl := newPanelService(t)
	ctl.ToggleSlot(0) // 主便签（标题 = 待办事项）
	ctl.ToggleSlot(1) // 辅助便签 1
	recs := ctl.AllRecords()
	if len(recs) != 2 {
		t.Fatalf("应有两张便签: %d", len(recs))
	}
	var mainRec, auxRec model.NoteRecord
	for _, r := range recs {
		if r.Slot == 0 {
			mainRec = r
		} else {
			auxRec = r
		}
	}

	// 辅助便签未锁定：生效样式 = 槽位色（雾蓝 #5A7FA8），带默认五类
	d, err := svc.GetStylePanel(auxRec.ID)
	if err != nil {
		t.Fatalf("GetStylePanel(aux): %v", err)
	}
	if d["locked"] != false || d["slot"] != 1 || d["md_render"] != false {
		t.Fatalf("辅助便签基础字段不符: %v", d)
	}
	style := d["style"].(model.NoteStyle)
	if style.BgR != 90 || style.BgG != 127 || style.BgB != 168 {
		t.Fatalf("未锁定辅助便签生效样式应为槽位色雾蓝: %+v", style)
	}
	cats := d["todoCats"].([]string)
	if len(cats) != 5 || cats[len(cats)-1] != model.TodoUnsorted {
		t.Fatalf("todoCats 应为默认五类且未分类恒末尾: %v", cats)
	}

	// 锁定后 locked=true（样式快照语义由控制器既有测试覆盖）
	if err := ctl.SetNoteStyleLock(auxRec.ID, true); err != nil {
		t.Fatal(err)
	}
	d, err = svc.GetStylePanel(auxRec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d["locked"] != true {
		t.Fatalf("锁定后 locked 应为 true: %v", d["locked"])
	}

	// 主便签 slot=0、固定标题
	d, err = svc.GetStylePanel(mainRec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d["slot"] != 0 || d["title"] != model.MainNoteTitle {
		t.Fatalf("主便签 slot/title 不符: %v", d)
	}

	// 不存在 → error
	if _, err := svc.GetStylePanel("no-such-id"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("缺失便签应报错: %v", err)
	}
}
