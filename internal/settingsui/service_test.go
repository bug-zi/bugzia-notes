package settingsui

import (
	"testing"

	"bugzia-notes/internal/model"
	"bugzia-notes/internal/store"
)

// ApplyMottoStyle：clamp 后落盘并触发回调（回调收到 clamp 后值）。
func TestApplyMottoStyleClampsSavesEmits(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewService(st, nil, nil, nil, "", "")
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
	s := NewService(st, nil, nil, nil, "", "")
	if err := s.ApplyMottoStyle(model.DefaultMottoStyle()); err != nil {
		t.Fatal(err)
	}
}
