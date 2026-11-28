// Package quote 语录面板数据源（v4.4.0）：bugzi_workspace 格言库
// （SQLite，只读）。召唤时短连接直读用完即关，不写库、无缓存。
package quote

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // 纯 Go 驱动（无 CGO），注册名 "sqlite"
)

// Quote 一条沉淀区格言。
type Quote struct {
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
// 只定路径，存在性校验留给 List（打开失败报错）。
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

// List 读全部沉淀区（settled 且未删）句子，按 sort 升序。mode=ro 只读连接，
// busy_timeout 兜底与 bugzi_workspace 写入并发；dbPath 转正斜杠拼 file: URI。
func List(dbPath string) ([]Quote, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, ErrNotFound
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT content, source FROM mottos WHERE status='settled' AND deleted_at IS NULL ORDER BY sort`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Quote
	for rows.Next() {
		var q Quote
		if err := rows.Scan(&q.Content, &q.Source); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}
