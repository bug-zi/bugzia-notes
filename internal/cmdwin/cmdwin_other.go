//go:build !windows

package cmdwin

// Toggle 非 Windows 空实现（平台只验收 Windows，纪律同 winutil）。
func Toggle(dataDir, workdir string) {}
