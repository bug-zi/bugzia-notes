package quote

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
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
		sort REAL NOT NULL DEFAULT 0, deleted_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	return path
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
	got, err := List(path)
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
	got, err := List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("空表应返回空切片, 实际 %d", len(got))
	}
}

// 库文件不存在 → ErrNotFound（面板显示「未找到格言库」）。
func TestListFileMissing(t *testing.T) {
	if _, err := List(filepath.Join(t.TempDir(), "nope.db")); !errors.Is(err, ErrNotFound) {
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
	if _, err := List(path); err == nil || errors.Is(err, ErrNotFound) {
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
