// Package wiki 知识卡片面板数据源（v5.1.0）：bugzi_workspace 万象库百科
// 模块。待学习区读（mode=ro 短连接）+「学会了/丢弃」写（mode=rw 短事务，
// 语句与 bugzi_workspace 自身实现完全一致，不引入其他写语义）；词条正文
// 读数据目录 md\wiki\<id>.md。目录定位逻辑同 quote 包（指针优先默认兜底），
// 本包不 import quote——保持 quote 包「只读」语义纯度。
package wiki

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // 纯 Go 驱动（无 CGO），注册名 "sqlite"
)

// LearnCard 一张待学习卡片的元数据（不含正文，正文按需 ReadCard）。
type LearnCard struct {
	ID      int    `json:"id"`
	Term    string `json:"term"`
	Summary string `json:"summary"`
	Section string `json:"section"`
}

// ErrNotFound bugzi.db 文件不存在（未装 bugzi_workspace 或数据目录搬走）。
var ErrNotFound = errors.New("知识库不存在")

// defaultDataDir bugzi_workspace 数据目录缺省位置（其 storage.ts 默认 D 盘
// 路径；实际目录以其指针文件 data_home.json 为准，见 ResolveDataDir）。
const defaultDataDir = `D:\app\myapp\bugzi_workspace\data\bugzi_workspace`

// ResolveDataDir 定位 bugzi_workspace 数据目录（md\wiki\ 正文前缀）：先读
// 指针文件 <appDataDir>\bugzi_workspace\data_home.json（{"dataDir":"..."}），
// 缺失/损坏/dataDir 空 → 回退缺省路径。
func ResolveDataDir(appDataDir string) string {
	if appDataDir != "" {
		data, err := os.ReadFile(filepath.Join(appDataDir, "bugzi_workspace", "data_home.json"))
		if err == nil {
			var ptr struct {
				DataDir string `json:"dataDir"`
			}
			if json.Unmarshal(data, &ptr) == nil && ptr.DataDir != "" {
				return ptr.DataDir
			}
		}
	}
	return defaultDataDir
}

// ResolveDBPath 定位 bugzi.db（= 数据目录下 bugzi.db）。只定路径，存在性
// 校验留给调用方（ListLearn/写操作打开失败报错）。
func ResolveDBPath(appDataDir string) string {
	return filepath.Join(ResolveDataDir(appDataDir), "bugzi.db")
}

// ListLearn 读全部待学习区（state='learn' 且未删）卡片元数据，id 降序
//（workspace wiki:learnEntries 同款口径，INNER JOIN 同构：分区悬空行
// workspace 自己也不显示）。mode=ro 短连接，busy_timeout 兜底并发。
func ListLearn(dbPath string) ([]LearnCard, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, ErrNotFound
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT e.id, e.term, e.summary, s.name FROM wiki_entries e
		JOIN wiki_sections s ON e.section_id = s.id
		WHERE e.state = 'learn' AND e.deleted_at IS NULL ORDER BY e.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LearnCard
	for rows.Next() {
		var c LearnCard
		if err := rows.Scan(&c.ID, &c.Term, &c.Summary, &c.Section); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReadCard 读一张卡片正文（数据目录 md\wiki\<id>.md；md_path 恒为该形态，
// workspace 插入后立即回填，实证其主进程代码）。文件缺失/读取失败返回空串
// 无 error——正文可缺（前端占位提示），不中断流转。
func ReadCard(dataDir string, id int) string {
	data, err := os.ReadFile(filepath.Join(dataDir, "md", "wiki", fmt.Sprintf("%d.md", id)))
	if err != nil {
		return ""
	}
	return string(data)
}

// nowIso workspace 同款时间戳：JS toISOString 形态（UTC 毫秒精度 Z 后缀）。
func nowIso() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// openRW 打开写连接（mode=rw + busy_timeout 兜底与 workspace 并发；单连接
// ——Discard 手动事务 BEGIN/COMMIT 必须同一连接，连接池会分配多连接）。
func openRW(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=rw&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// MarkLearned 标记已学会（workspace wiki:setLearned(id,true) 原样语句，
// pool 守卫保留）。单条 UPDATE 自带原子性，无需显式事务。
func MarkLearned(dbPath string, id int) error {
	if _, err := os.Stat(dbPath); err != nil {
		return ErrNotFound
	}
	db, err := openRW(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`UPDATE wiki_entries SET state = 'learned', updated_at = ? WHERE id = ? AND state != 'pool'`, nowIso(), id)
	return err
}

// Discard 丢弃进 workspace 回收站（workspace item:discard → discardToRecycle
// 原样语义）：单事务两步——整行存档进 recycle_bin + 软删 deleted_at，任一步
// 失败整体回滚。手动事务（BEGIN IMMEDIATE 起步拿写锁，busy_timeout 生效）。
func Discard(dbPath string, id int) error {
	if _, err := os.Stat(dbPath); err != nil {
		return ErrNotFound
	}
	db, err := openRW(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err = db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	rollback := func(orig error) error {
		_, _ = db.Exec("ROLLBACK")
		return orig
	}
	// 整行存档（SELECT * → 列名 map；workspace 还原只读 source/item_id，
	// payload 为存档，键序无关）。
	row, err := queryRowAny(db, `SELECT * FROM wiki_entries WHERE id = ?`, id)
	if err != nil {
		return rollback(err)
	}
	if row == nil {
		return rollback(fmt.Errorf("词条不存在: %d", id))
	}
	payload, err := json.Marshal(row)
	if err != nil {
		return rollback(err)
	}
	now := nowIso()
	if _, err = db.Exec(`INSERT INTO recycle_bin (source, item_id, payload, created_at) VALUES ('wiki', ?, ?, ?)`, id, string(payload), now); err != nil {
		return rollback(err)
	}
	if _, err = db.Exec(`UPDATE wiki_entries SET deleted_at = ? WHERE id = ?`, now, id); err != nil {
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
