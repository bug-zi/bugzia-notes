// paths.go 数据/图片目录解析与遗留数据迁移。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"bugzia-notes/internal/store"
	"bugzia-notes/internal/updater"
)

// appRelDir exe 同目录下的应用子目录（data=数据 / picture=粘贴图片，v4.2.0）。
// go run / go test 时 exe 在 Go 工具链临时构建目录里，此时回退用工作目录，
// 使开发运行与正式运行共用项目内同一份数据。
func appRelDir(name string) string {
	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("无法确定可执行文件路径: %v", err)
	}
	exeDir := filepath.Dir(exe)
	if underGoBuildTmp(exeDir) {
		if wd, werr := os.Getwd(); werr == nil {
			return filepath.Join(wd, name)
		}
	}
	return filepath.Join(exeDir, name)
}

func configDir() string { return appRelDir("data") }

// userConfigDirSafe os.UserConfigDir 失败返回空串（quote.ResolveDBPath
// 空串回退默认 D 盘路径）。
func userConfigDirSafe() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return dir
}

func pictureDir() string { return appRelDir("picture") }

// cmdWorkDir cmd 窗口起始目录解析（v4.8.0）：设置值优先，空/不存在回退
// exe 同目录（go run 时为构建临时目录，同 picDir 先例）；解析失败可能为空，
// cmdwin 侧空串走系统默认目录。
func cmdWorkDir(st *store.Store) string {
	wd := st.Settings().CmdWorkDir
	if wd == "" {
		wd = updater.ExeDir()
	}
	if fi, err := os.Stat(wd); err != nil || !fi.IsDir() {
		wd = updater.ExeDir()
	}
	return wd
}

// underGoBuildTmp 判断目录是否位于 go 工具链构建产物的落点内。覆盖两类
// 布局：旧版 %Temp%\go-build*；Go 1.12 起的构建缓存 GOCACHE（默认
// %LocalAppData%\go-build，go run / go test 产物在 <hash>-d 子目录，exe
// 恰好也叫 bugzia-notes.exe——2026-12-31 自启动劫持事故根因：守卫原先
// 只认 Temp，缓存里的 go run 产物被误判为稳定版）。
func underGoBuildTmp(dir string) bool {
	clean := filepath.Clean(dir)
	for _, root := range goBuildRoots() {
		rel, err := filepath.Rel(filepath.Clean(root), clean)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		// Temp 布局靠 rel 中的 go-build 段识别；GOCACHE 根本身即 go-build
		// 目录，其下任意深度都是构建产物
		if strings.Contains(root, "go-build") ||
			strings.Contains(filepath.ToSlash(rel), "go-build") {
			return true
		}
	}
	return false
}

// goBuildRoots go 构建产物候选根目录：系统临时目录 + 构建缓存目录
//（os.UserCacheDir 取不到时只查临时目录）。
func goBuildRoots() []string {
	roots := []string{os.TempDir()}
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		roots = append(roots, filepath.Join(cache, "go-build"))
	}
	return roots
}

// legacyConfigDir 旧版数据目录（v1 的 %APPDATA%\bugzia-notes）。
func legacyConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "bugzia-notes")
}

// migrateLegacyDataDir 一次性迁移入口：旧位置 = v1 的 %APPDATA%\bugzia-notes。
func migrateLegacyDataDir(newDir string) {
	migrateLegacyData(newDir, legacyConfigDir())
}

// migrateLegacyData 一次性迁移：旧位置有而新位置缺的 notes.json /
// settings.json 复制过来，随后清理旧目录（数据不再占 C 盘）。
// 幂等：新位置已有的文件以新为准；旧目录不存在则无事发生；清理失败
// 留待下次启动重试。
func migrateLegacyData(newDir, legacy string) {
	if legacy == "" || strings.EqualFold(filepath.Clean(legacy), filepath.Clean(newDir)) {
		return
	}
	if _, err := os.ReadDir(legacy); err != nil {
		return // 旧目录不存在/不可读，无事可做
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		log.Printf("[migrate] 创建数据目录失败: %v", err)
		return
	}
	for _, name := range []string{"notes.json", "settings.json"} {
		dst := filepath.Join(newDir, name)
		if _, err := os.Stat(dst); err == nil {
			continue // 新位置已有，以新为准
		}
		data, err := os.ReadFile(filepath.Join(legacy, name))
		if err != nil {
			continue // 旧位置也没有这份文件
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			log.Printf("[migrate] 写入 %s 失败: %v", dst, err)
			continue
		}
		log.Printf("[migrate] 已迁移 %s -> %s", filepath.Join(legacy, name), dst)
	}
	for _, name := range []string{"notes.json", "settings.json"} {
		if _, err := os.Stat(filepath.Join(newDir, name)); err != nil {
			continue // 新位置没有这份文件，不能删旧副本
		}
		if err := os.Remove(filepath.Join(legacy, name)); err != nil && !os.IsNotExist(err) {
			log.Printf("[migrate] 清理旧数据 %s 失败: %v", name, err)
			return
		}
	}
	// 仅当旧目录已空才会成功；残留杂物时留目录不动
	if err := os.Remove(legacy); err == nil {
		log.Printf("[migrate] 旧数据目录已删除: %s", legacy)
	}
}
