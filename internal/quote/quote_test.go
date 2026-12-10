package quote

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// mkDB 临时建格言库（与线库同 schema 的最小子集），返回库文件路径。
func mkDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bugzi.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE mottos (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		content TEXT NOT NULL, source TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'draft',
		note_path TEXT, sort REAL NOT NULL DEFAULT 0, deleted_at TEXT,
		created_at TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE recycle_bin (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		source TEXT NOT NULL, item_id INTEGER NOT NULL,
		payload TEXT NOT NULL, created_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return path
}

// dbQueryRow 测试断言用：直连读一行。
func dbQueryRow(t *testing.T, path, query string, dest ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(query).Scan(dest...); err != nil {
		t.Fatal(err)
	}
}

func seed(t *testing.T, path string, rows ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, r := range rows {
		if _, err := db.Exec(r); err != nil {
			t.Fatal(err)
		}
	}
}

// List 只收 settled 且未删除的句子，按 sort 排序。
func TestListSettledOnlySorted(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('甲', '出处甲', 'settled', 2.0)`,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('乙', '出处乙', 'settled', 1.0)`,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('草', 'x', 'draft', 0.5)`,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('正', 'x', 'formal', 0.8)`,
		`INSERT INTO mottos (content, source, status, sort, deleted_at) VALUES ('删', 'x', 'settled', 0.3, '2026-01-01')`,
	)
	got, err := List(path, "settled")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("应只收 2 条 settled 未删, 实际 %d: %+v", len(got), got)
	}
	if got[0].Content != "乙" || got[1].Content != "甲" {
		t.Fatalf("应按 sort 升序（乙 1.0 → 甲 2.0）, 实际 %+v", got)
	}
	if got[1].Source != "出处甲" {
		t.Fatalf("source 应带出, 实际 %q", got[1].Source)
	}
}

// 空表返回空切片而非 nil 语义错误。
func TestListEmpty(t *testing.T) {
	path := mkDB(t)
	got, err := List(path, "settled")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("空表应返回空切片, 实际 %d", len(got))
	}
}

// 库文件不存在 → ErrNotFound（面板显示「未找到格言库」）。
func TestListFileMissing(t *testing.T) {
	if _, err := List(filepath.Join(t.TempDir(), "nope.db"), "settled"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, 实际 %v", err)
	}
}

// 库存在但无 mottos 表 → 普通错误（读取失败文案），不是 ErrNotFound。
func TestListNoTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bugzi.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// 驱动惰性连接：须真正执行一条 DDL 让库文件落盘（否则 Stat 失败误判 ErrNotFound）
	if _, err := db.Exec("CREATE TABLE other (x)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := List(path, "settled"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("无表应报普通错误, 实际 %v", err)
	}
}

// ResolveDBPath：指针文件优先。
func TestResolveDBPathPointer(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "bugzi_workspace")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "data_home.json"),
		[]byte(`{"dataDir":"E:\\moved\\data"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ResolveDBPath(dir)
	if got != filepath.Join("E:\\moved\\data", "bugzi.db") {
		t.Fatalf("指针优先, 实际 %q", got)
	}
}

// ResolveDBPath：指针缺失 / 损坏 / dataDir 空 → 回退默认 D 盘路径。
func TestResolveDBPathFallback(t *testing.T) {
	def := filepath.Join(`D:\app\myapp\bugzi_workspace\data\bugzi_workspace`, "bugzi.db")
	if got := ResolveDBPath(t.TempDir()); got != def {
		t.Fatalf("无指针应回退默认, 实际 %q", got)
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "bugzi_workspace")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "data_home.json"), []byte(`{bad json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveDBPath(dir); got != def {
		t.Fatalf("坏指针应回退默认, 实际 %q", got)
	}
	if got := ResolveDBPath(""); got != def {
		t.Fatalf("空 appDataDir 应回退默认, 实际 %q", got)
	}
}

// List("draft") 只收草稿区未删句子（v5.2.0 草稿区视图口径）。
func TestListDraftArea(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status) VALUES ('草一', '源一', 'draft')`,
		`INSERT INTO mottos (content, source, status) VALUES ('草二', '源二', 'draft')`,
		`INSERT INTO mottos (content, source, status) VALUES ('沉', 'x', 'settled')`,
		`INSERT INTO mottos (content, source, status, deleted_at) VALUES ('删', 'x', 'draft', '2026-01-01')`,
	)
	got, err := List(path, "draft")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Content != "草一" || got[1].Content != "草二" {
		t.Fatalf("draft 区应只收 2 条未删且按 sort,id 序, 实际 %+v", got)
	}
	if got[0].ID == 0 || got[0].ID == got[1].ID {
		t.Fatalf("载荷应带唯一 id, 实际 %+v", got)
	}
}

// SetStatus：draft → settled 纯 DB 流转（status/sort=目标区头-1/updated_at ISO 形态）。
func TestSetStatusDraftToSettled(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('沉一', 'x', 'settled', 5.0)`,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('草', 'x', 'draft', 3.0)`,
	)
	// 草稿句 id=2；settled 区头 MIN=5 → 新 sort=4
	if err := SetStatus(path, 2, "settled"); err != nil {
		t.Fatal(err)
	}
	var status string
	var sort float64
	var updated string
	dbQueryRow(t, path, `SELECT status, sort, updated_at FROM mottos WHERE id = 2`,
		&status, &sort, &updated)
	if status != "settled" {
		t.Fatalf("status 应为 settled, 实际 %q", status)
	}
	if sort != 4.0 {
		t.Fatalf("sort 应为目标区头-1（4.0）, 实际 %v", sort)
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`).MatchString(updated) {
		t.Fatalf("updated_at 应为 toISOString UTC 毫秒形态, 实际 %q", updated)
	}
}

// SetStatus：settled → formal 建笔记文件 + 写 note_path；formal 区空 sort=0。
func TestSetStatusToFormalCreatesNote(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status, sort) VALUES ('句', '源', 'settled', 1.0)`,
	)
	if err := SetStatus(path, 1, "formal"); err != nil {
		t.Fatal(err)
	}
	var notePath, status string
	var sort float64
	dbQueryRow(t, path, `SELECT COALESCE(note_path, ''), status, sort FROM mottos WHERE id = 1`,
		&notePath, &status, &sort)
	if notePath != "md/mottos/1.md" || status != "formal" || sort != 0 {
		t.Fatalf("转正应写 note_path/status/sort=0（formal 区空）, 实际 %q %q %v", notePath, status, sort)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "md", "mottos", "1.md"))
	if err != nil {
		t.Fatalf("笔记文件应已创建: %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("笔记文件应为空（workspace mdCreate 语义）, 实际 %q", data)
	}
}

// SetStatus：目标笔记文件已存在 → 跳过不覆盖（mdCreate 语义），note_path 照写。
func TestSetStatusFormalNoteExistsKept(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status) VALUES ('句', '源', 'settled')`,
	)
	noteDir := filepath.Join(filepath.Dir(path), "md", "mottos")
	if err := os.MkdirAll(noteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noteDir, "1.md"), []byte("用户笔记"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(path, 1, "formal"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(noteDir, "1.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "用户笔记" {
		t.Fatalf("已存在笔记文件不应覆盖, 实际 %q", data)
	}
}

// SetStatus：已有 note_path 且文件为旧模板头 → 剥头保留正文。
func TestSetStatusFormalStripsLegacyHeader(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status, note_path) VALUES ('旧句', '旧源', 'settled', 'md/mottos/1.md')`,
	)
	noteDir := filepath.Join(filepath.Dir(path), "md", "mottos")
	if err := os.MkdirAll(noteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	noteFile := filepath.Join(noteDir, "1.md")
	body := "# 旧句\n\n> 旧源\n\n正文第一行\n"
	if err := os.WriteFile(noteFile, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(path, 1, "formal"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(noteFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "正文第一行\n" {
		t.Fatalf("应剥模板头保留正文, 实际 %q", data)
	}
}

// SetStatus：已有 note_path 但内容非模板头 → 文件不动（防误删正文）。
func TestSetStatusFormalHeaderMismatchUntouched(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status, note_path) VALUES ('旧句', '旧源', 'settled', 'md/mottos/1.md')`,
	)
	noteDir := filepath.Join(filepath.Dir(path), "md", "mottos")
	if err := os.MkdirAll(noteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	noteFile := filepath.Join(noteDir, "1.md")
	if err := os.WriteFile(noteFile, []byte("# 用户自写标题\n\n正文"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(path, 1, "formal"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(noteFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "# 用户自写标题\n\n正文" {
		t.Fatalf("非模板头文件不应改动, 实际 %q", data)
	}
}

// SetStatus：非白名单 status 拒绝（面板不提供回草稿）。
func TestSetStatusInvalidStatusRejected(t *testing.T) {
	path := mkDB(t)
	seed(t, path, `INSERT INTO mottos (content, source, status) VALUES ('句', 'x', 'draft')`)
	if err := SetStatus(path, 1, "draft"); err == nil {
		t.Fatal("draft 不在白名单应报错")
	}
	if err := SetStatus(path, 1, ""); err == nil {
		t.Fatal("空 status 应报错")
	}
}

// SetStatus：行不存在报错（workspace 同时删了它）。
func TestSetStatusRowMissing(t *testing.T) {
	path := mkDB(t)
	if err := SetStatus(path, 99, "settled"); err == nil {
		t.Fatal("行不存在应报错")
	}
}

// SetStatus：库文件缺失 → ErrNotFound。
func TestSetStatusFileMissing(t *testing.T) {
	if err := SetStatus(filepath.Join(t.TempDir(), "nope.db"), 1, "settled"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, 实际 %v", err)
	}
}

// Discard：软删 + recycle_bin 整行存档（workspace item:discard('mottos') 同款），
// 软删后 List 不再返回；笔记文件不碰。
func TestDiscardSoftDeleteArchives(t *testing.T) {
	path := mkDB(t)
	seed(t, path,
		`INSERT INTO mottos (content, source, status, note_path) VALUES ('句', '源', 'settled', 'md/mottos/1.md')`,
	)
	if err := Discard(path, 1); err != nil {
		t.Fatal(err)
	}
	var deleted, notePath string
	dbQueryRow(t, path, `SELECT COALESCE(deleted_at, ''), COALESCE(note_path, '') FROM mottos WHERE id = 1`,
		&deleted, &notePath)
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`).MatchString(deleted) {
		t.Fatalf("deleted_at 应为 toISOString 形态, 实际 %q", deleted)
	}
	if notePath != "md/mottos/1.md" {
		t.Fatalf("Discard 不应碰 note_path, 实际 %q", notePath)
	}
	var rbSource string
	var itemID int
	var payload string
	dbQueryRow(t, path, `SELECT source, item_id, payload FROM recycle_bin WHERE item_id = 1`,
		&rbSource, &itemID, &payload)
	if rbSource != "mottos" {
		t.Fatalf("recycle source 应为 mottos, 实际 %q", rbSource)
	}
	if !strings.Contains(payload, `"content":"句"`) {
		t.Fatalf("payload 应为整行 JSON 存档, 实际 %q", payload)
	}
	got, err := List(path, "settled")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("软删后 List 不应再返回, 实际 %+v", got)
	}
}

// Discard：行不存在报错且无半事务（recycle_bin 无残留）。
func TestDiscardRowMissingNoHalfTx(t *testing.T) {
	path := mkDB(t)
	if err := Discard(path, 99); err == nil {
		t.Fatal("行不存在应报错")
	}
	var n int
	dbQueryRow(t, path, `SELECT COUNT(*) FROM recycle_bin`, &n)
	if n != 0 {
		t.Fatalf("无半事务（recycle_bin 应空）, 实际 %d", n)
	}
}

// Discard：库文件缺失 → ErrNotFound。
func TestDiscardFileMissing(t *testing.T) {
	if err := Discard(filepath.Join(t.TempDir(), "nope.db"), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, 实际 %v", err)
	}
}
