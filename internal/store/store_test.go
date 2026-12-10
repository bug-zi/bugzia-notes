package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bugzia-notes/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func rec(id string, pinned bool) model.NoteRecord {
	r := model.NewRecord("内容-"+id, 240, 220, pinned)
	r.ID = id
	return r
}

func TestLoadNotesMissingReturnsEmpty(t *testing.T) {
	s := newTestStore(t)
	if got := s.LoadNotes(); len(got) != 0 {
		t.Fatalf("缺失文件应返回空: %v", got)
	}
}

func TestLoadNotesCorruptFallsBackToEmpty(t *testing.T) {
	s := newTestStore(t)
	_ = os.WriteFile(s.NotesPath(), []byte("{oops"), 0o644)
	if got := s.LoadNotes(); len(got) != 0 {
		t.Fatalf("损坏文件应回退空表: %v", got)
	}
}

func TestLoadNotesLegacyBareArray(t *testing.T) {
	s := newTestStore(t)
	legacy := `[{"id":"x","content":"c","x":-1,"y":-1,"w":240,"h":220,"pinned":true}]`
	_ = os.WriteFile(s.NotesPath(), []byte(legacy), 0o644)
	got := s.LoadNotes()
	if len(got) != 1 || got[0].ID != "x" {
		t.Fatalf("裸数组形状应被兼容: %v", got)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	s := newTestStore(t)
	want := []model.NoteRecord{rec("a", true), rec("b", true)}
	if err := s.SaveNotesNow(want); err != nil {
		t.Fatalf("SaveNotesNow: %v", err)
	}
	if _, err := os.Stat(s.NotesPath() + ".tmp"); err == nil {
		t.Fatalf("原子写后不应残留 tmp 文件")
	}
	got := s.LoadNotes()
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("往返不一致: %v", got)
	}
}

func TestSaveEmptyListPersistsEmpty(t *testing.T) {
	s := newTestStore(t)
	_ = s.SaveNotesNow([]model.NoteRecord{rec("a", true)})
	if err := s.SaveNotesNow([]model.NoteRecord{}); err != nil {
		t.Fatalf("SaveNotesNow: %v", err)
	}
	if got := s.LoadNotes(); len(got) != 0 {
		t.Fatalf("全销毁后应落盘空数组: %v", got)
	}
}

func TestDebounceCoalescesWrites(t *testing.T) {
	s := newTestStore(t)
	s.delay = 10 * time.Millisecond
	writes := 0
	s.onNotesSaved = func() { writes++ }
	s.ScheduleNotesSave([]model.NoteRecord{rec("a", true)})
	s.ScheduleNotesSave([]model.NoteRecord{rec("a", true), rec("b", true)})
	time.Sleep(80 * time.Millisecond)
	if writes != 1 {
		t.Fatalf("多次调度应合并为一次写盘，实际 %d 次", writes)
	}
	if got := s.LoadNotes(); len(got) != 2 {
		t.Fatalf("应保存最后一次快照: %v", got)
	}
}

func TestCloseFlushesPending(t *testing.T) {
	s := newTestStore(t)
	s.delay = time.Hour // 故意拉长，证明 Close 强制冲刷
	s.ScheduleNotesSave([]model.NoteRecord{rec("a", true)})
	s.Close()
	if got := s.LoadNotes(); len(got) != 1 {
		t.Fatalf("Close 应冲刷未落盘内容: %v", got)
	}
}

func TestSettingsRoundTripWithNormalization(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	def := model.DefaultSettings()
	def.Note.W = 300
	if err := s.SaveSettingsNow(def); err != nil {
		t.Fatalf("SaveSettingsNow: %v", err)
	}
	if got := s.Settings().Note.W; got != 300 {
		t.Fatalf("设置应已保存: %d", got)
	}
	// 损坏回退默认
	_ = os.WriteFile(s.SettingsPath(), []byte("garbage"), 0o644)
	s2, _ := New(dir)
	if got := s2.Settings().Note.W; got != 240 {
		t.Fatalf("损坏的 settings.json 应回退默认: %d", got)
	}
}

func recycleEntry(id, content string, deletedAt int64) model.RecycleEntry {
	return model.RecycleEntry{
		ID: id, Content: content,
		CreatedAt: deletedAt - 100, UpdatedAt: deletedAt - 10, DeletedAt: deletedAt,
	}
}

func TestAddRecycleEntryPersistsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	s.AddRecycleEntry(recycleEntry("a", "旧内容", 1000))
	s.AddRecycleEntry(recycleEntry("b", "新内容", 2000))
	got := s.RecycleEntries()
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Fatalf("应头插保持新到旧: %+v", got)
	}
	// 立即写盘（不走防抖）：新开 Store 重读仍在
	s2, _ := New(dir)
	if got2 := s2.RecycleEntries(); len(got2) != 2 || got2[0].ID != "b" {
		t.Fatalf("重启后回收站应仍在: %+v", got2)
	}
}

func TestAddRecycleEntryTrimsTo100(t *testing.T) {
	s := newTestStore(t)
	for i := 0; i < model.RecycleMaxEntries+5; i++ {
		s.AddRecycleEntry(recycleEntry(fmt.Sprintf("n%d", i), "c", int64(i)))
	}
	got := s.RecycleEntries()
	if len(got) != model.RecycleMaxEntries {
		t.Fatalf("应裁剪到 %d 条: %d", model.RecycleMaxEntries, len(got))
	}
	if got[0].ID != fmt.Sprintf("n%d", model.RecycleMaxEntries+4) {
		t.Fatalf("最新一条应保留在头部: %+v", got[0])
	}
	if got[len(got)-1].ID != fmt.Sprintf("n%d", 5) {
		t.Fatalf("最旧 5 条应被裁掉，尾部应为 n5: %+v", got[len(got)-1])
	}
}

func TestLoadRecycleCorruptFallsBackToEmpty(t *testing.T) {
	s := newTestStore(t)
	_ = os.WriteFile(s.RecyclePath(), []byte("{oops"), 0o644)
	s2, _ := New(filepath.Dir(s.RecyclePath()))
	if got := s2.RecycleEntries(); len(got) != 0 {
		t.Fatalf("损坏 recycle.json 应回退空表: %v", got)
	}
}

func writeNotesFileV1(t *testing.T, path string, recs []model.NoteRecord) {
	t.Helper()
	data, err := json.MarshalIndent(map[string]any{"version": 1, "notes": recs}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadNotesV1MigratesLatestToMain(t *testing.T) {
	s := newTestStore(t)
	dir := filepath.Dir(s.NotesPath())
	a, b, c := rec("a", true), rec("b", true), rec("c", true)
	a.UpdatedAt, b.UpdatedAt, c.UpdatedAt = 100, 300, 200
	b.X, b.Y = 30, 40
	b.Content = "newest"
	writeNotesFileV1(t, s.NotesPath(), []model.NoteRecord{a, b, c})

	got := s.LoadNotes()
	if len(got) != 1 {
		t.Fatalf("应只保留最新 1 张: %+v", got)
	}
	if got[0].ID != "b" || got[0].Slot != model.SlotMain {
		t.Fatalf("最新一张应升级为主便签: %+v", got[0])
	}
	if got[0].X != 30 || got[0].Y != 40 || got[0].Content != "newest" {
		t.Fatalf("字段应全保留: %+v", got[0])
	}
	if got[0].Title != model.MainNoteTitle {
		t.Fatalf("v1 直迁应补默认标题: %+v", got[0])
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "notes.json.bak-*"))
	if len(matches) != 1 {
		t.Fatalf("应有一个备份文件: %v", matches)
	}
	// 幂等：盘上已是 v2，再次加载同结果
	if again := s.LoadNotes(); len(again) != 1 || again[0].ID != "b" {
		t.Fatalf("二次加载应幂等: %+v", again)
	}
}

func TestLoadNotesBareArrayMigratesToMain(t *testing.T) {
	s := newTestStore(t)
	legacy := `[{"id":"x","content":"c","x":-1,"y":-1,"w":240,"h":220,"pinned":true,"updated_at":1}]`
	_ = os.WriteFile(s.NotesPath(), []byte(legacy), 0o644)
	got := s.LoadNotes()
	if len(got) != 1 || got[0].ID != "x" || got[0].Slot != model.SlotMain {
		t.Fatalf("裸数组 legacy 应迁移为主便签: %+v", got)
	}
}

func TestLoadSettingsV1InheritsCreateToMain(t *testing.T) {
	dir := t.TempDir()
	v1 := `{"version":1,"note":{"bg_r":1,"bg_g":2,"bg_b":3,"w":240,"h":220,"radius":10,"font_size":14,"bg_alpha":0.9},` +
		`"hotkeys":{"toggle":"alt+n","create":"ctrl+m","destroy_current":""}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := s.Settings()
	if got.Hotkeys.Main != "ctrl+m" {
		t.Fatalf("create 应继承给 main: %q", got.Hotkeys.Main)
	}
	if got.Hotkeys.DestroyCurrent != "" {
		t.Fatalf("v1 空键位应保留（禁用）: %q", got.Hotkeys.DestroyCurrent)
	}
	def := model.DefaultSettings()
	if got.Hotkeys.Aux1 != def.Hotkeys.Aux1 || got.Hotkeys.Aux5 != def.Hotkeys.Aux5 {
		t.Fatalf("辅助键应填默认: %+v", got.Hotkeys)
	}
	if got.AuxColors != def.AuxColors {
		t.Fatalf("五色应填默认: %+v", got.AuxColors)
	}
	// 落盘后盘上应为 v2（重读不再走升级分支）
	if err := s.SaveSettingsNow(got); err != nil {
		t.Fatal(err)
	}
	s2, _ := New(dir)
	if s2.Settings().Hotkeys.Main != "ctrl+m" {
		t.Fatal("v2 落盘重读应保持 main")
	}
}

func TestLoadSettingsV2TrustsFileValues(t *testing.T) {
	dir := t.TempDir()
	v2 := `{"version":2,"note":{"bg_r":1,"bg_g":2,"bg_b":3,"w":240,"h":220,"radius":10,"font_size":14,"bg_alpha":0.9},` +
		`"hotkeys":{"toggle":"","main":"ctrl+m","destroy_current":"","aux1":"","aux2":"alt+9","aux3":"","aux4":"","aux5":""},` +
		`"aux_colors":[{"r":1,"g":2,"b":3},{"r":4,"g":5,"b":6},{"r":7,"g":8,"b":9},{"r":10,"g":11,"b":12},{"r":13,"g":14,"b":15}]}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := New(dir)
	got := s.Settings()
	if got.Hotkeys.Toggle != "" || got.Hotkeys.Aux1 != "" {
		t.Fatal("v2 留空应保持禁用，不补默认")
	}
	if got.Hotkeys.Main != "ctrl+m" || got.Hotkeys.Aux2 != "alt+9" {
		t.Fatalf("v2 显式值应信任: %+v", got.Hotkeys)
	}
	if got.AuxColors[4] != (model.NoteColor{R: 13, G: 14, B: 15}) {
		t.Fatalf("v2 五色应信任文件: %+v", got.AuxColors)
	}
}

func TestLoadNotesV2AssignsDefaultTitles(t *testing.T) {
	s := newTestStore(t)
	a, b := rec("a", true), rec("b", true)
	b.Title = "购物清单"
	data, err := json.MarshalIndent(map[string]any{"version": 2, "notes": []model.NoteRecord{a, b}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.NotesPath(), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got := s.LoadNotes()
	if got[0].Title != model.MainNoteTitle {
		t.Fatalf("空标题应按序补默认: %+v", got[0])
	}
	if got[1].Title != "购物清单" {
		t.Fatalf("已有标题应保留并参与占用判定: %+v", got[1])
	}
	raw, _ := os.ReadFile(s.NotesPath())
	if !strings.Contains(string(raw), `"version": 3`) {
		t.Fatalf("v2 加载后应就地重写为 v3: %s", raw)
	}
	if again := s.LoadNotes(); again[0].Title != model.MainNoteTitle || again[1].Title != "购物清单" {
		t.Fatalf("二次加载应幂等: %+v", again)
	}
}

func TestLoadNotesV3EmptyTitleFilledInMemory(t *testing.T) {
	s := newTestStore(t)
	a := rec("a", true)
	a.Title = ""
	data, err := json.MarshalIndent(map[string]any{"version": 3, "notes": []model.NoteRecord{a}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.NotesPath(), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got := s.LoadNotes()
	if got[0].Title != model.MainNoteTitle {
		t.Fatalf("v3 空标题应内存补默认（主便签默认名为待办事项）: %+v", got[0])
	}
}

// v3 记录 round-trip：Fixed 字段持久化保留（钉住，v3.3.0）。
func TestNotesRoundTripKeepsFixed(t *testing.T) {
	s := newTestStore(t)
	recFB := rec("fb", true)
	recFB.Fixed = true
	if err := s.SaveNotesNow([]model.NoteRecord{recFB}); err != nil {
		t.Fatal(err)
	}
	got := s.LoadNotes()
	if len(got) != 1 || !got[0].Fixed {
		t.Fatalf("fixed 字段应持久化: %+v", got)
	}
}

// 旧版写入的 v3 文件没有 fixed 键：读入为 false，不迁移不报错。
func TestLoadNotesV3WithoutFixedKey(t *testing.T) {
	s := newTestStore(t)
	body := `{"version":3,"notes":[{"id":"n1","content":"","title":"便签1","x":-1,"y":-1,"w":240,"h":220,"pinned":true,"slot":1,"created_at":1,"updated_at":1,"style":null}]}`
	if err := os.WriteFile(s.NotesPath(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := s.LoadNotes()
	if len(got) != 1 || got[0].Fixed {
		t.Fatalf("缺 fixed 键应读为 false: %+v", got)
	}
}

// v3 记录 round-trip：MDRender 字段持久化保留（MD 渲染，v4.1.0）。
func TestNotesRoundTripKeepsMDRender(t *testing.T) {
	s := newTestStore(t)
	recMD := rec("md", true)
	recMD.MDRender = true
	if err := s.SaveNotesNow([]model.NoteRecord{recMD}); err != nil {
		t.Fatal(err)
	}
	got := s.LoadNotes()
	if len(got) != 1 || !got[0].MDRender {
		t.Fatalf("md_render 字段应持久化: %+v", got)
	}
}

// 旧版写入的 v3 文件没有 md_render 键：读入为 false，不迁移不报错。
func TestLoadNotesV3WithoutMDRenderKey(t *testing.T) {
	s := newTestStore(t)
	body := `{"version":3,"notes":[{"id":"n1","content":"","title":"便签1","x":-1,"y":-1,"w":240,"h":220,"pinned":true,"slot":1,"created_at":1,"updated_at":1,"style":null}]}`
	if err := os.WriteFile(s.NotesPath(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := s.LoadNotes()
	if len(got) != 1 || got[0].MDRender {
		t.Fatalf("缺 md_render 键应读为 false: %+v", got)
	}
}

// done.json round-trip：头插保序（新到旧）、无上限不裁剪、重开仍在。
func TestDoneRoundTripNewestFirstNoCap(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 150; i++ {
		st.AddDoneEntry(model.DoneEntry{ID: fmt.Sprintf("id%d", i), Text: fmt.Sprintf("任务%d", i), Category: "日常", DoneAt: int64(1000 + i)})
	}
	got := st.DoneEntries()
	if len(got) != 150 {
		t.Fatalf("无上限不应裁剪: %d", len(got))
	}
	if got[0].ID != "id149" || got[149].ID != "id0" {
		t.Fatalf("应新到旧头插: first=%s last=%s", got[0].ID, got[149].ID)
	}
	st.Close()
	st2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if again := st2.DoneEntries(); len(again) != 150 || again[0].ID != "id149" {
		t.Fatalf("重开应恢复留痕: %d %s", len(again), again[0].ID)
	}
}

// RemoveDoneEntry 按 id 删除并返回条目；不存在报 false。
func TestRemoveDoneEntryByID(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.AddDoneEntry(model.DoneEntry{ID: "a", Text: "甲", Category: "日常", DoneAt: 1})
	st.AddDoneEntry(model.DoneEntry{ID: "b", Text: "乙", Category: "作业", DoneAt: 2})
	e, ok := st.RemoveDoneEntry("a")
	if !ok || e.Text != "甲" {
		t.Fatalf("应删中 a: %+v %v", e, ok)
	}
	got := st.DoneEntries()
	if len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("应只剩 b: %+v", got)
	}
	if _, ok := st.RemoveDoneEntry("zz"); ok {
		t.Fatal("不存在的 id 应报 false")
	}
}

// RewriteDoneCategories 批量改写分类名（改名/合并/删除联动），立即落盘。
func TestRewriteDoneCategories(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.AddDoneEntry(model.DoneEntry{ID: "a", Text: "甲", Category: "旧名", DoneAt: 1})
	st.AddDoneEntry(model.DoneEntry{ID: "b", Text: "乙", Category: "日常", DoneAt: 2})
	st.RewriteDoneCategories(map[string]string{"旧名": "未分类"})
	got := st.DoneEntries()
	if got[1].Category != "未分类" || got[0].Category != "日常" {
		t.Fatalf("应只改命中的: %+v", got)
	}
	st.Close()
	st2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if st2.DoneEntries()[1].Category != "未分类" {
		t.Fatalf("改写应落盘: %+v", st2.DoneEntries())
	}
}

// done.json 损坏回退空表。
func TestLoadDoneCorruptFallsBackToEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "done.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := st.DoneEntries(); len(got) != 0 {
		t.Fatalf("损坏应回退空表: %+v", got)
	}
}

// settings：todo_categories 缺省回退默认五类（零迁移）。
func TestLoadSettingsTodoCategoriesDefault(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	want := model.DefaultTodoCategories()
	got := st.Settings().TodoCategories
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("[%d] got %v want %v", i, got, want)
		}
	}
}

// settings：todo_categories round-trip（settingsFile 带字段落盘）。
func TestSaveSettingsRoundTripTodoCategories(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := st.Settings()
	cur.TodoCategories = []string{"a", "未分类"}
	if err := st.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	got := st2.Settings().TodoCategories
	if len(got) != 2 || got[0] != "a" || got[1] != "未分类" {
		t.Fatalf("round-trip 失败: %v", got)
	}
}

// settings：无 settings.json → 全默认（含语录键 alt+0，v4.4.0）。
func TestDefaultSettingsMotto(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Motto; got != "alt+0" {
		t.Fatalf("默认语录键应为 alt+0, 实际 %q", got)
	}
}

// settings：旧 v2 文件无 motto 键（语录面板上线前）→ 补默认 alt+0。
func TestLoadSettingsMottoDefaultOnLegacy(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Motto; got != "alt+0" {
		t.Fatalf("旧文件缺 motto 键应补默认 alt+0, 实际 %q", got)
	}
}

// settings：motto 键存在但空串 = 用户主动禁用，不补默认（完全信任文件值）。
func TestLoadSettingsMottoExplicitEmptyDisabled(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n","motto":""},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Motto; got != "" {
		t.Fatalf("显式空串 = 禁用应保持空, 实际 %q", got)
	}
}

// settings：motto round-trip（落盘重读保持）。
func TestSaveSettingsRoundTripMotto(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Settings()
	cur.Hotkeys.Motto = "alt+q"
	if err := s.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got := s2.Settings().Hotkeys.Motto; got != "alt+q" {
		t.Fatalf("round-trip 应保持 alt+q, 实际 %q", got)
	}
}

// settings：旧 v2 文件无 cmd 键（v4.8.0 前）→ 补默认 alt+1。
func TestLoadSettingsCmdDefaultOnLegacy(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Cmd; got != "alt+1" {
		t.Fatalf("旧文件缺 cmd 键应补默认 alt+1, 实际 %q", got)
	}
}

// settings：cmd 键存在但空串 = 用户主动禁用，不补默认。
func TestLoadSettingsCmdExplicitEmptyDisabled(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n","cmd":""},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Cmd; got != "" {
		t.Fatalf("显式空串 = 禁用应保持空, 实际 %q", got)
	}
}

// v4.8.0 aux 后移迁移：旧默认整组 → 后移；任一自定义 → 整组不动；
// 已后移文件幂等；空串(禁用)不动。
func TestShiftAuxHotkeys(t *testing.T) {
	shift := func(a1, a2, a3, a4, a5 string) (string, string, string, string, string) {
		h := model.HotkeySettings{Aux1: a1, Aux2: a2, Aux3: a3, Aux4: a4, Aux5: a5}
		shiftAuxHotkeys(&h)
		return h.Aux1, h.Aux2, h.Aux3, h.Aux4, h.Aux5
	}
	if a1, a2, a3, a4, a5 := shift("alt+1", "alt+2", "alt+3", "alt+4", "alt+5"); a1 != "alt+2" || a2 != "alt+3" || a3 != "alt+4" || a4 != "alt+5" || a5 != "alt+6" {
		t.Fatalf("旧默认整组应后移为 alt+2~alt+6: %s %s %s %s %s", a1, a2, a3, a4, a5)
	}
	if a1, _, _, _, _ := shift("alt+1", "alt+2", "alt+3", "alt+4", "ctrl+5"); a1 != "alt+1" {
		t.Fatalf("任一自定义应整组不动: %s", a1)
	}
	if a1, _, _, _, _ := shift("alt+2", "alt+3", "alt+4", "alt+5", "alt+6"); a1 != "alt+2" {
		t.Fatalf("已后移文件应幂等不动: %s", a1)
	}
	if a1, _, _, _, _ := shift("", "alt+2", "alt+3", "alt+4", "alt+5"); a1 != "" {
		t.Fatalf("空串(禁用)应保持不动: %s", a1)
	}
}

// v4.8.0 组合迁移：旧默认文件 → cmd 补默认 + aux 后移，重读幂等。
func TestLoadSettingsMigrateCmdAndAuxCombined(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n","main":"alt+c","destroy_current":"alt+z","aux1":"alt+1","aux2":"alt+2","aux3":"alt+3","aux4":"alt+4","aux5":"alt+5","motto":"alt+0"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Settings().Hotkeys
	if h.Cmd != "alt+1" || h.Aux1 != "alt+2" || h.Aux5 != "alt+6" {
		s.Close()
		t.Fatalf("组合迁移不对: %+v", h)
	}
	s.Close()
	// 重读幂等：内存迁移结果不含旧默认整组
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	h2 := s2.Settings().Hotkeys
	if h2.Cmd != "alt+1" || h2.Aux1 != "alt+2" || h2.Aux5 != "alt+6" {
		t.Fatalf("重读应幂等: %+v", h2)
	}
}

// settings：cmd_workdir round-trip。
func TestSaveSettingsRoundTripCmdWorkDir(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Settings()
	cur.CmdWorkDir = `D:\Code`
	if err := s.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got := s2.Settings().CmdWorkDir; got != `D:\Code` {
		t.Fatalf("cmd_workdir round-trip 应保持, 实际 %q", got)
	}
}

// v4 迁移：主便签默认标题「便签n」→「待办事项」，content 中未配置的
// 「【名】」标题行自动补进 todo_categories（未分类之前）；幂等。
func TestMigrateV4MainTitleAndHeaders(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":3,"notes":[{"id":"m","content":"【自定义】\n任务A","title":"便签1","x":-1,"y":-1,"w":240,"h":220,"pinned":true,"slot":0,"created_at":1,"updated_at":1,"style":null}]}`
	if err := os.WriteFile(filepath.Join(dir, "notes.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := st.LoadNotes()
	if len(got) != 1 || got[0].Title != model.MainNoteTitle {
		t.Fatalf("主便签应改名为「待办事项」: %+v", got)
	}
	cats := st.Settings().TodoCategories
	iCustom, iUn := -1, -1
	for i, c := range cats {
		if c == "自定义" {
			iCustom = i
		}
		if c == model.TodoUnsorted {
			iUn = i
		}
	}
	if iCustom < 0 || iUn < 0 || iCustom >= iUn {
		t.Fatalf("自定义应插在未分类之前: %v", cats)
	}
	again := st.LoadNotes()
	if again[0].Title != model.MainNoteTitle {
		t.Fatalf("迁移应幂等: %+v", again)
	}
	st.Close()
}

// v4 迁移：自定义标题不动。
func TestMigrateV4KeepsCustomTitle(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":3,"notes":[{"id":"m","content":"","title":"我的清单","x":-1,"y":-1,"w":240,"h":220,"pinned":true,"slot":0,"created_at":1,"updated_at":1,"style":null}]}`
	if err := os.WriteFile(filepath.Join(dir, "notes.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got := st.LoadNotes()
	if len(got) != 1 || got[0].Title != "我的清单" {
		t.Fatalf("自定义标题不应被迁移改写: %+v", got)
	}
}

// settings：旧 v2 文件无 motto_style 键（v4.6.0 上线前）→ 补默认玫红 0.9。
func TestLoadSettingsMottoStyleDefaultOnLegacy(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ms := s.Settings().MottoStyle
	if ms.BgR != 201 || ms.BgG != 88 || ms.BgB != 119 || ms.BgAlpha != 0.9 {
		t.Fatalf("缺 motto_style 键应补默认玫红 0.9, 实际 %+v", ms)
	}
}

// settings：motto_style round-trip；显式黑底 + alpha 1 是合法状态，
// 不得被缺键探测或归一误判回默认。
func TestSaveSettingsRoundTripMottoStyleExplicitBlack(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Settings()
	cur.MottoStyle = model.MottoStyle{BgR: 0, BgG: 0, BgB: 0, BgAlpha: 1}
	if err := s.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	ms := s2.Settings().MottoStyle
	if ms.BgR != 0 || ms.BgG != 0 || ms.BgB != 0 || ms.BgAlpha != 1 {
		t.Fatalf("显式黑底 alpha1 应原样保持, 实际 %+v", ms)
	}
}

// settings：手工编辑越界字段归一（颜色截 0~255，alpha 越界回默认 0.9）。
func TestLoadSettingsMottoStyleNormalizesHandEdit(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null],"motto_style":{"bg_r":300,"bg_g":-5,"bg_b":88,"bg_alpha":0}}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ms := s.Settings().MottoStyle
	if ms.BgR != 255 || ms.BgG != 0 || ms.BgB != 88 || ms.BgAlpha != 0.9 {
		t.Fatalf("越界字段应归一, 实际 %+v", ms)
	}
}

// settings：损坏文件回退全默认（含语录样式默认）。
func TestLoadSettingsCorruptFallsBackDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ms := s.Settings().MottoStyle; ms != model.DefaultMottoStyle() {
		t.Fatalf("损坏文件应回退默认, 实际 %+v", ms)
	}
}

// settings：旧 v2 文件无 hotkeys.knowledge 键（知识卡片上线前）→ 补默认 alt+9。
func TestLoadSettingsKnowledgeDefaultOnLegacy(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Knowledge; got != "alt+9" {
		t.Fatalf("旧文件缺 knowledge 键应补默认 alt+9, 实际 %q", got)
	}
}

// settings：knowledge 键存在但空串 = 用户主动禁用，不补默认。
func TestLoadSettingsKnowledgeExplicitEmptyDisabled(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n","knowledge":""},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.Knowledge; got != "" {
		t.Fatalf("显式空串 = 禁用应保持空, 实际 %q", got)
	}
}

// settings：旧文件无 knowledge_style 键 → 补默认玫红 0.9（视觉零变化）。
func TestLoadSettingsKnowledgeStyleDefaultOnLegacy(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ks := s.Settings().KnowledgeStyle
	if ks.BgR != 201 || ks.BgG != 88 || ks.BgB != 119 || ks.BgAlpha != 0.9 {
		t.Fatalf("缺 knowledge_style 键应补默认玫红 0.9, 实际 %+v", ks)
	}
}

// settings：显式 knowledge_style 完全信任（黑底 alpha 1 是合法状态，同 motto_style 先例）。
func TestLoadSettingsKnowledgeStyleExplicitTrusted(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null],"knowledge_style":{"bg_r":0,"bg_g":0,"bg_b":0,"bg_alpha":1}}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ks := s.Settings().KnowledgeStyle
	if ks.BgR != 0 || ks.BgAlpha != 1 {
		t.Fatalf("显式黑底 alpha1 应保留, 实际 %+v", ks)
	}
}

// settings：knowledge + knowledge_style round-trip。
func TestSaveSettingsRoundTripKnowledge(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Settings()
	cur.Hotkeys.Knowledge = "alt+k"
	cur.KnowledgeStyle = model.KnowledgeStyle{BgR: 40, BgG: 60, BgB: 90, BgAlpha: 0.8}
	if err := s.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got := s2.Settings()
	if got.Hotkeys.Knowledge != "alt+k" {
		t.Fatalf("knowledge round-trip 应保持 alt+k, 实际 %q", got.Hotkeys.Knowledge)
	}
	if got.KnowledgeStyle != (model.KnowledgeStyle{BgR: 40, BgG: 60, BgB: 90, BgAlpha: 0.8}) {
		t.Fatalf("knowledge_style round-trip 应保持, 实际 %+v", got.KnowledgeStyle)
	}
}

// settings：默认设置含 motto_area = alt+shift+0（v5.2.0）。
func TestDefaultSettingsMottoArea(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.MottoArea; got != "alt+shift+0" {
		t.Fatalf("默认 motto_area 应为 alt+shift+0, 实际 %q", got)
	}
}

// settings：旧文件无 motto_area 键 → 补默认 alt+shift+0。
func TestLoadSettingsMottoAreaDefaultOnLegacy(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.MottoArea; got != "alt+shift+0" {
		t.Fatalf("旧文件缺 motto_area 键应补默认 alt+shift+0, 实际 %q", got)
	}
}

// settings：motto_area 键存在但空串 = 用户主动禁用，不补默认。
func TestLoadSettingsMottoAreaExplicitEmptyDisabled(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n","motto_area":""},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Settings().Hotkeys.MottoArea; got != "" {
		t.Fatalf("显式空串 = 禁用应保持空, 实际 %q", got)
	}
}

// settings：motto_area round-trip。
func TestSaveSettingsRoundTripMottoArea(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Settings()
	cur.Hotkeys.MottoArea = "ctrl+alt+0"
	if err := s.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got := s2.Settings().Hotkeys.MottoArea; got != "ctrl+alt+0" {
		t.Fatalf("motto_area 应 round-trip, 实际 %q", got)
	}
}

// settings：motto_panel/knowledge_panel round-trip（v5.3.0 面板几何持久化）。
func TestSaveSettingsRoundTripPanelGeom(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Settings()
	cur.MottoPanel = model.PanelGeom{X: 120, Y: 80, W: 400, H: 300}
	cur.KnowledgePanel = model.PanelGeom{X: -40, Y: -20, W: 500, H: 600}
	if err := s.SaveSettingsNow(cur); err != nil {
		t.Fatal(err)
	}
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got := s2.Settings()
	if got.MottoPanel != (model.PanelGeom{X: 120, Y: 80, W: 400, H: 300}) {
		t.Fatalf("motto_panel round-trip 应保持, 实际 %+v", got.MottoPanel)
	}
	if got.KnowledgePanel != (model.PanelGeom{X: -40, Y: -20, W: 500, H: 600}) {
		t.Fatalf("knowledge_panel round-trip 应保持, 实际 %+v", got.KnowledgePanel)
	}
}

// settings：旧文件无 panel 几何键 → 读零值（W==0 = 未记录，建窗走默认，零迁移）。
func TestLoadSettingsPanelGeomLegacyZero(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":2,"note":{},"hotkeys":{"toggle":"alt+n"},"aux_colors":[null,null,null,null,null]}`
	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := s.Settings()
	if got.MottoPanel != (model.PanelGeom{}) || got.KnowledgePanel != (model.PanelGeom{}) {
		t.Fatalf("旧文件应读零值（未记录）, 实际 %+v / %+v", got.MottoPanel, got.KnowledgePanel)
	}
}
