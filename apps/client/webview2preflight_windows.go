//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// mbSetForeground：w32 没有导出这个标志。没有它，双击启动时（没有前台窗口可归属）
// 错误框可能被压在其它窗口后面，用户照样以为什么都没发生。
const mbSetForeground uint = 0x00010000

// mediumIntegrityRID 是 Windows 完整性级别 Medium 的 RID（Low=0x1000、High=0x3000）。
const mediumIntegrityRID = 0x2000

// preflightWebView2DataDir 在创建 WebView2 之前确认其用户数据目录可写。
//
// 不可写时弹出原生错误框说明原因和处理办法，然后以 startupExitCodePreflightFailed 终止。
// 这类失败（最常见的是 exe 带着沙箱的 Low 完整性标签）在代码里修不了，
// 但绝不能像 Wails 默认行为那样只写一行日志就静默退出。
func preflightWebView2DataDir(logPath string) {
	dir := webview2DataDir()
	if dir == "" {
		return
	}
	err := probeWritableDir(dir)
	if err == nil {
		return
	}
	low := false
	if rid, ilErr := integrityLevelRID(); ilErr == nil {
		low = rid < mediumIntegrityRID
	}
	fatalStartupDialog(webview2DataDirMessage(dir, err, low, executablePath(), logPath))
}

// integrityLevelRID 返回当前进程令牌的完整性级别 RID：
// 0x1000=Low、0x2000=Medium、0x3000=High、0x4000=System。
//
// 进程级别 = min(用户令牌级别, 可执行文件上的标签)，所以带 Low 标签的 exe
// 即使由管理员双击启动，进程也还是 Low。
func integrityLevelRID() (uint32, error) {
	token := windows.GetCurrentProcessToken()
	class := uint32(windows.TokenIntegrityLevel)
	var size uint32
	if err := windows.GetTokenInformation(token, class, nil, 0, &size); err != windows.ERROR_INSUFFICIENT_BUFFER {
		return 0, fmt.Errorf("GetTokenInformation(TokenIntegrityLevel) size: %w", err)
	}
	if size == 0 {
		return 0, errors.New("GetTokenInformation(TokenIntegrityLevel) returned an empty label")
	}
	buf := make([]byte, size)
	if err := windows.GetTokenInformation(token, class, &buf[0], size, &size); err != nil {
		return 0, fmt.Errorf("GetTokenInformation(TokenIntegrityLevel): %w", err)
	}
	sid := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0])).Label.Sid
	n := sid.SubAuthorityCount()
	if n == 0 {
		return 0, errors.New("integrity label SID has no sub-authority")
	}
	return sid.SubAuthority(uint32(n - 1)), nil
}

// fatalStartupDialog 弹出模态错误框，把压成单行的正文同时写进启动日志，然后终止进程。
func fatalStartupDialog(body string) {
	log.Printf("[startup] 前置检查失败，即将退出：%s", strings.ReplaceAll(body, "\n", " | "))
	w32.MessageBox(0, body, "HPF Reader 无法启动", w32.MB_OK|w32.MB_ICONERROR|mbSetForeground)
	os.Exit(startupExitCodePreflightFailed)
}
