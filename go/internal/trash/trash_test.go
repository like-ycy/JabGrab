package trash

import (
	"path/filepath"
	"strings"
	"testing"
)

// 这两条只走 Move 的公共校验，不真正调用各平台的回收站实现，
// 在任何系统上跑测试都不会往用户的回收站里丢东西。
func TestMoveRejectsEmptyPath(t *testing.T) {
	err := Move("   ")
	if err == nil || !strings.Contains(err.Error(), "没有可删除的文件") {
		t.Fatalf("空路径应被拒绝，实际: %v", err)
	}
}

func TestMoveReportsMissingFile(t *testing.T) {
	err := Move(filepath.Join(t.TempDir(), "missing.mkv"))
	if err == nil || !strings.Contains(err.Error(), "文件不可用") {
		t.Fatalf("不存在的文件应报错，实际: %v", err)
	}
}
