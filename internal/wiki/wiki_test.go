package wiki

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	_ "modernc.org/sqlite"
)

// mkWikiDB 临时建万象库（与线库同 schema 的最小子集），返回库文件路径与数据目录。
func mkWikiDB(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "bugzi.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, ddl := range []string{
		`CREATE TABLE wiki_sections (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			sort INTEGER NOT NULL,
			created_at TEXT NOT NULL)`,
		`CREATE TABLE wiki_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			section_id INTEGER REFERENCES wiki_sections(id) ON DELETE SET NULL,
			term TEXT NOT NULL,
			summary TEXT NOT NULL,
			md_path TEXT NOT NULL,
			origin TEXT NOT NULL DEFAULT 'ai',
			state TEXT NOT NULL DEFAULT 'learned',
			quiz_graduated INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			deleted_at TEXT)`,
		`CREATE TABLE recycle_bin (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source TEXT NOT NULL,
			item_id INTEGER NOT NULL,
			payload TEXT NOT NULL,
			created_at TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	return dbPath, dir
}

// seedCard 插入一张卡片，返回 id。
func seedCard(t *testing.T, dbPath, state, term string, sectionID int) int {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r, err := db.Exec(`INSERT INTO wiki_entries (section_id, term, summary, md_path, state, created_at, updated_at)
		VALUES (?, ?, '一句摘要', '', ?, '2026-01-01', '2026-01-01')`, sectionID, term, state)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return int(id)
}

// ListLearn 只收 learn 态未删卡片，id 降序，带分区名。
func TestListLearnFiltersAndOrders(t *testing.T) {
	dbPath, _ := mkWikiDB(t)
	db, _ := sql.Open("sqlite", dbPath)
	db.Exec(`INSERT INTO wiki_sections (id, name, sort, created_at) VALUES (1, '数学', 0, '2026-01-01')`)
	db.Close()
	iLearn := seedCard(t, dbPath, "learn", "旧卡", 1)
	iLearn2 := seedCard(t, dbPath, "learn", "新卡", 1)
	seedCard(t, dbPath, "pool", "池卡", 1)     // pool 不进待学习区
	seedCard(t, dbPath, "learned", "学会卡", 1) // learned 不进
	seedCard(t, dbPath, "learn", "已删卡", 1)
	db, _ = sql.Open("sqlite", dbPath)
	db.Exec(`UPDATE wiki_entries SET deleted_at = '2026-02-01' WHERE term = '已删卡'`)
	db.Close()

	got, err := ListLearn(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("应只收 2 张 learn 未删, 实际 %d: %+v", len(got), got)
	}
	if got[0].ID != iLearn2 || got[1].ID != iLearn {
		t.Fatalf("应 id 降序（新卡在前）, 实际 %+v", got)
	}
	if got[0].Section != "数学" || got[0].Term != "新卡" || got[0].Summary != "一句摘要" {
		t.Fatalf("元数据应带全, 实际 %+v", got[0])
	}
}

// ListLearn：库文件不存在 → ErrNotFound。
func TestListLearnFileMissing(t *testing.T) {
	if _, err := ListLearn(filepath.Join(t.TempDir(), "nope.db")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, 实际 %v", err)
	}
}

// ListLearn：库存在但无 wiki_entries 表 → 普通错误。
func TestListLearnNoTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bugzi.db")
	db, _ := sql.Open("sqlite", path)
	if _, err := db.Exec("PRAGMA user_version = 0"); err != nil { // 真正落盘建文件（Open/Close 惰性不建）
		t.Fatal(err)
	}
	db.Close()
	if _, err := ListLearn(path); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("无表应报普通错误, 实际 %v", err)
	}
}

// MarkLearned：learn → learned，updated_at 为 UTC 毫秒 ISO 形态。
func TestMarkLearnedFlipsState(t *testing.T) {
	dbPath, _ := mkWikiDB(t)
	id := seedCard(t, dbPath, "learn", "卡", 1)
	if err := MarkLearned(dbPath, id); err != nil {
		t.Fatal(err)
	}
	db, _ := sql.Open("sqlite", dbPath)
	defer db.Close()
	var state, updated string
	if err := db.QueryRow(`SELECT state, updated_at FROM wiki_entries WHERE id = ?`, id).Scan(&state, &updated); err != nil {
		t.Fatal(err)
	}
	if state != "learned" {
		t.Fatalf("应翻为 learned, 实际 %q", state)
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`).MatchString(updated) {
		t.Fatalf("updated_at 应为 toISOString 形态, 实际 %q", updated)
	}
}

// MarkLearned：pool 守卫——pool 行不误翻（workspace 同款语句语义）。
func TestMarkLearnedPoolGuard(t *testing.T) {
	dbPath, _ := mkWikiDB(t)
	id := seedCard(t, dbPath, "pool", "池卡", 1)
	if err := MarkLearned(dbPath, id); err != nil {
		t.Fatal(err)
	}
	db, _ := sql.Open("sqlite", dbPath)
	defer db.Close()
	var state string
	if err := db.QueryRow(`SELECT state FROM wiki_entries WHERE id = ?`, id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "pool" {
		t.Fatalf("pool 行不应被翻, 实际 %q", state)
	}
}

// Discard：软删 + recycle_bin 整行存档，两步同事务；列表不再返回。
func TestDiscardSoftDeletesAndArchives(t *testing.T) {
	dbPath, _ := mkWikiDB(t)
	db, _ := sql.Open("sqlite", dbPath)
	db.Exec(`INSERT INTO wiki_sections (id, name, sort, created_at) VALUES (2, '文学', 1, '2026-01-01')`)
	db.Close()
	id := seedCard(t, dbPath, "learn", "要丢的卡", 2)

	if err := Discard(dbPath, id); err != nil {
		t.Fatal(err)
	}
	db, _ = sql.Open("sqlite", dbPath)
	defer db.Close()
	var deleted string
	if err := db.QueryRow(`SELECT deleted_at FROM wiki_entries WHERE id = ?`, id).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted == "" {
		t.Fatal("deleted_at 应已写入")
	}
	var source string
	var payload []byte
	if err := db.QueryRow(`SELECT source, payload FROM recycle_bin WHERE item_id = ?`, id).Scan(&source, &payload); err != nil {
		t.Fatalf("recycle_bin 应有存档: %v", err)
	}
	if source != "wiki" {
		t.Fatalf("source 应为 wiki, 实际 %q", source)
	}
	var row map[string]any
	if err := json.Unmarshal(payload, &row); err != nil {
		t.Fatalf("payload 应为整行 JSON: %v", err)
	}
	if row["term"] != "要丢的卡" || row["state"] != "learn" {
		t.Fatalf("payload 应含整行字段, 实际 %v", row)
	}
	got, err := ListLearn(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("软删后 ListLearn 不应再返回, 实际 %+v", got)
	}
}

// Discard：行不存在报错且不残留半事务（recycle_bin 无记录）。
func TestDiscardMissingRowNoPartial(t *testing.T) {
	dbPath, _ := mkWikiDB(t)
	if err := Discard(dbPath, 999); err == nil {
		t.Fatal("行不存在应报错")
	}
	db, _ := sql.Open("sqlite", dbPath)
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM recycle_bin`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("不应残留存档, 实际 %d 条", n)
	}
}

// ReadCard：命中读全文；缺失返回空串无 error。
func TestReadCard(t *testing.T) {
	_, dir := mkWikiDB(t)
	sub := filepath.Join(dir, "md", "wiki")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "7.md"), []byte("# 词条\n\n## 一句话定义\n内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadCard(dir, 7); got != "# 词条\n\n## 一句话定义\n内容" {
		t.Fatalf("应读出全文, 实际 %q", got)
	}
	if got := ReadCard(dir, 8); got != "" {
		t.Fatalf("缺失应返回空串, 实际 %q", got)
	}
}

// ResolveDBPath / ResolveDataDir：指针优先。
func TestResolvePointer(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "bugzi_workspace")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "data_home.json"),
		[]byte(`{"dataDir":"E:\\moved\\data"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveDataDir(dir); got != `E:\moved\data` {
		t.Fatalf("指针优先, 实际 %q", got)
	}
	if got := ResolveDBPath(dir); got != filepath.Join(`E:\moved\data`, "bugzi.db") {
		t.Fatalf("db 路径应在指针目录下, 实际 %q", got)
	}
}

// ResolveDataDir：指针缺失 / 损坏 / dataDir 空 → 回退默认 D 盘路径。
func TestResolveFallback(t *testing.T) {
	if got := ResolveDataDir(t.TempDir()); got != `D:\app\myapp\bugzi_workspace\data\bugzi_workspace` {
		t.Fatalf("无指针应回退默认, 实际 %q", got)
	}
	if got := ResolveDataDir(""); got != `D:\app\myapp\bugzi_workspace\data\bugzi_workspace` {
		t.Fatalf("空 appDataDir 应回退默认, 实际 %q", got)
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "bugzi_workspace")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "data_home.json"), []byte(`{bad json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveDataDir(dir); got != `D:\app\myapp\bugzi_workspace\data\bugzi_workspace` {
		t.Fatalf("坏指针应回退默认, 实际 %q", got)
	}
}
