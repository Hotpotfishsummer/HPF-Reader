package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeWritableDirCreatesMissingDirAndLeavesNothingBehind(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "a", "b") // 不存在：应当被创建
	if err := probeWritableDir(dir); err != nil {
		t.Fatalf("expected the directory to be writable, got %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("probe file was left behind: %v", entries)
	}
}

func TestProbeWritableDirReportsUnwritablePath(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	// 父路径是普通文件：目录建不出来，等价于 WebView2 用不了这个数据目录。
	if err := probeWritableDir(filepath.Join(blocker, "child")); err == nil {
		t.Fatal("expected an error when the parent is a regular file")
	}
}

// 路径规则一旦偏离 Wails 默认值，所有用户的登录态都会丢。这条测试把它钉死。
func TestWebview2DataDirFollowsWailsDefault(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("AppData", appData)
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("Executable: %v", err)
	}
	want := filepath.Join(appData, filepath.Base(exe))
	if got := webview2DataDir(); got != want {
		t.Fatalf("webview2DataDir() = %q, want %q", got, want)
	}
}

func TestWebview2DataDirMessageLowIntegrity(t *testing.T) {
	const exe = `C:\work\client.exe`
	const dataDir = `C:\Users\u\AppData\Roaming\client.exe`
	msg := webview2DataDirMessage(dataDir, errors.New("Access is denied."), true, exe, "")
	for _, want := range []string{
		"目录：" + dataDir,
		"错误：Access is denied.",
		`icacls "` + exe + `" /setintegritylevel M`,
		"低完整性级别",
		"%AppData%", // 必须原样出现，不能被 fmt 吃掉
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message is missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "详情见日志") {
		t.Errorf("message must not point at a log file that is not being written:\n%s", msg)
	}
}

func TestWebview2DataDirMessageGeneric(t *testing.T) {
	msg := webview2DataDirMessage("D", errors.New("disk full"), false, "E", `C:\log\startup.log`)
	for _, want := range []string{"目录：D", "错误：disk full", "访问权限", `详情见日志：C:\log\startup.log`} {
		if !strings.Contains(msg, want) {
			t.Errorf("message is missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "icacls") {
		t.Errorf("generic message must not suggest the Low-integrity fix:\n%s", msg)
	}
}
