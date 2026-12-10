// Package quote 语录面板数据源（v4.4.0）：bugzi_workspace 格言库。
// 读（mode=ro 短连接）草稿区/沉淀区两视图；写（v5.2.0 起，mode=rw 短连接）
// 仅 SetStatus 流转——动作与 bugzi_workspace 自身 mottos:setStatus 完全
// 一致（含 formal 转正的笔记文件副作用），不引入其他写语义。
// 召唤时短连接直读用完即关，无缓存。
package quote

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go 驱动（无 CGO），注册名 "sqlite"
)

// Quote 一条格言（草稿区/沉淀区视图共用；id 供流转按钮写操作定位）。
type Quote struct {
	ID      int    `json:"id"`
	Content string `json:"content"`
	Source  string `json:"source"`
}

// ErrNotFound bugzi.db 文件不存在（未装 bugzi_workspace 或数据目录搬走）。
var ErrNotFound = errors.New("格言库不存在")

// defaultDataDir bugzi_workspace 数据目录缺省位置（其 storage.ts 默认 D 盘
// 路径；实际目录以其指针文件 data_home.json 为准，见 ResolveDBPath）。
const defaultDataDir = `D:\app\myapp\bugzi_workspace\data\bugzi_workspace`

// ResolveDBPath 定位 bugzi.db：先读指针文件 <appDataDir>\bugzi_workspace\
// data_home.json（{"dataDir":"..."}），缺失/损坏/dataDir 空 → 回退缺省路径。
// 只定路径，存在性校验留给 List/SetStatus（打开失败报错）。
func ResolveDBPath(appDataDir string) string {
	if appDataDir != "" {
		data, err := os.ReadFile(filepath.Join(appDataDir, "bugzi_workspace", "data_home.json"))
		if err == nil {
			var ptr struct {
				DataDir string `json:"dataDir"`
			}
			if json.Unmarshal(data, &ptr) == nil && ptr.DataDir != "" {
				return filepath.Join(ptr.DataDir, "bugzi.db")
			}
		}
	}
	return filepath.Join(defaultDataDir, "bugzi.db")
}

// List 读指定区（status = 'draft'|'settled'）全部未删句子，按 sort,id 升序
//（workspace mottos:list 同口径）。mode=ro 只读连接，busy_timeout 兜底与
// bugzi_workspace 写入并发；dbPath 转正斜杠拼 file: URI。
func List(dbPath, status string) ([]Quote, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, ErrNotFound
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id, content, source FROM mottos WHERE status = ? AND deleted_at IS NULL ORDER BY sort, id`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Quote
	for rows.Next() {
		var q Quote
		if err := rows.Scan(&q.ID, &q.Content, &q.Source); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// nowIso workspace 同款时间戳：JS toISOString 形态（UTC 毫秒精度 Z 后缀）。
func nowIso() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// SetStatus 流转句子到目标区（面板「入沉淀区/入正式区」按钮，v5.2.0）。
// workspace mottos:setStatus 同款动作：status 白名单只放行 settled/formal
//（面板不提供回草稿）；formal 补笔记副作用——note_path 空则建空文件
// md/mottos/<id>.md（已存在跳过不覆盖，同 workspace mdCreate 语义）+ 写
// note_path，已有则剥旧模板头（读失败/不匹配静默跳过，同
// stripMottoNoteHeader）；最后 UPDATE status/sort/updated_at，sort = 目标区
// 头（MIN(sort)-1，空区 0），updated_at = toISOString UTC 毫秒形态。三条
// 动作非事务（同 workspace：文件失败报错返回，已写的 note_path 不回滚）。
func SetStatus(dbPath string, id int, status string) error {
	if status != "settled" && status != "formal" {
		return fmt.Errorf("非法目标区: %q", status)
	}
	if _, err := os.Stat(dbPath); err != nil {
		return ErrNotFound
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=rw&_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close()
	// 先查行（workspace setStatus 无条件 SELECT 同语义）：不存在报错；
	// note_path 用 NullString——该列 NULL 即「无笔记」（workspace JS null
	// falsy 同语义），Scan 进 string 会报错。
	var notePath sql.NullString
	var content, source string
	if err := db.QueryRow(`SELECT note_path, content, source FROM mottos WHERE id = ?`, id).
		Scan(&notePath, &content, &source); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("句子不存在: %d", id)
		}
		return err
	}
	if status == "formal" {
		if !notePath.Valid || notePath.String == "" {
			rel := "md/mottos/" + fmt.Sprintf("%d.md", id)
			abs := filepath.Join(filepath.Dir(dbPath), filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return err
			}
			f, ferr := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if ferr != nil && !errors.Is(ferr, os.ErrExist) {
				return ferr // 已存在跳过（同 mdCreate），其余失败报错
			}
			if ferr == nil {
				f.Close()
			}
			if _, err := db.Exec(`UPDATE mottos SET note_path = ? WHERE id = ?`, rel, id); err != nil {
				return err
			}
		} else {
			stripMottoNoteHeader(filepath.Join(filepath.Dir(dbPath), filepath.FromSlash(notePath.String)), content, source)
		}
	}
	var head sql.NullFloat64
	if err := db.QueryRow(`SELECT MIN(sort) FROM mottos WHERE status = ? AND deleted_at IS NULL`, status).
		Scan(&head); err != nil {
		return err
	}
	sort := 0.0 // 空区头为 0（workspace mottoHeadSort 同语义）
	if head.Valid {
		sort = head.Float64 - 1
	}
	_, err = db.Exec(`UPDATE mottos SET status = ?, sort = ?, updated_at = ? WHERE id = ?`,
		status, sort, nowIso(), id)
	return err
}

// stripMottoNoteHeader 剥格言笔记旧模板头（workspace 同名函数移植）：仅当
// 文件以 `# {content}\n\n> {source}\n` 精确开头（或宽松正则匹配出处行）时
// 剥离并清掉剥后残留的行首空行；不匹配/读失败静默返回不阻断转正。
func stripMottoNoteHeader(absPath, content, source string) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return // 笔记文件缺失等，跳过（不阻断转正）
	}
	c := string(data)
	header := "# " + content + "\n\n> " + source + "\n"
	var rest string
	switch {
	case c == header:
		rest = ""
	case strings.HasPrefix(c, header):
		rest = c[len(header):]
	default:
		m := regexp.MustCompile(`^# ` + regexp.QuoteMeta(content) + `\n\n> [^\n]*\n`).FindStringIndex(c)
		if m == nil {
			return
		}
		rest = c[m[1]:]
	}
	_ = os.WriteFile(absPath, []byte(strings.TrimLeft(rest, "\n")), 0o644)
}

// Discard 丢弃进 bugzi_workspace 回收站（workspace item:discard('mottos') →
// discardToRecycle 原样语义，v5.2.0 增量）：显式事务两步——软删 deleted_at +
// recycle_bin 整行存档，任一步失败整体回滚。不碰笔记文件（workspace 仅
// hardDelete 永久删除时清理 note_path 附属）。手动事务 BEGIN IMMEDIATE 起步
// 拿写锁，单连接保证 BEGIN/写步/COMMIT 同连接（同 wiki.Discard 先例）。
func Discard(dbPath string, id int) error {
	if _, err := os.Stat(dbPath); err != nil {
		return ErrNotFound
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=rw&_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	rollback := func(orig error) error {
		_, _ = db.Exec("ROLLBACK")
		return orig
	}
	row, err := queryRowAny(db, `SELECT * FROM mottos WHERE id = ?`, id)
	if err != nil {
		return rollback(err)
	}
	if row == nil {
		return rollback(fmt.Errorf("句子不存在: %d", id))
	}
	payload, err := json.Marshal(row)
	if err != nil {
		return rollback(err)
	}
	now := nowIso()
	if _, err = db.Exec(`UPDATE mottos SET deleted_at = ? WHERE id = ?`, now, id); err != nil {
		return rollback(err)
	}
	if _, err = db.Exec(`INSERT INTO recycle_bin (source, item_id, payload, created_at) VALUES ('mottos', ?, ?, ?)`, id, string(payload), now); err != nil {
		return rollback(err)
	}
	_, err = db.Exec("COMMIT")
	return err
}

// queryRowAny 单行 SELECT * → 列名 map（值保留驱动原生类型）；无行返回 nil。
func queryRowAny(db *sql.DB, query string, args ...any) (map[string]any, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, nil // 无行
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	row := make(map[string]any, len(cols))
	for i, c := range cols {
		row[c] = vals[i]
	}
	return row, nil
}
