package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// startupExitCodePreflightFailed 是启动前置检查失败时的退出码。
// Wails 自己的 WebView2 失败路径是 os.Exit(1)，两者据此区分。
const startupExitCodePreflightFailed = 2

// webview2DataDir 返回 WebView2 的用户数据目录，规则与 Wails v3 的默认值逐字一致：
// %AppData%/<exe 文件名>。
//
// 算出来的路径会同时用于两处：传给 Wails（Windows.WebviewUserDataPath）和启动前置检查。
// 它必须与 Wails 的默认值保持一致——用户的登录态、localStorage 都存在这个目录里，
// 路径一变就等于所有用户被登出。取不到可执行文件路径时返回空串，交给 Wails 用默认值。
func webview2DataDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(os.Getenv("AppData"), filepath.Base(exe))
}

// executablePath 返回当前可执行文件的路径，取不到时返回空串。只用于给用户拼处理命令。
func executablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

// probeWritableDir 确保 dir 存在，并在其中真正写入再删除一个探针文件。
// 只确认"目录存在"不够：WebView2 要在里面创建 EBWebView 和一批文件。
func probeWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	probe, err := os.CreateTemp(dir, ".write-probe-*")
	if err != nil {
		return err
	}
	name := probe.Name()
	_ = probe.Close()
	return os.Remove(name)
}

// lowIntegrityDialogFormat 在 exePath 不可写、且进程以低完整性级别运行时使用，
// 需要两个 %s（都是 exePath）。%AppData% 写成 %%，因为这段文字会经过 fmt。
const lowIntegrityDialogFormat = `原因：本程序正以「低完整性级别」运行——可执行文件带有沙箱权限标签
（常见于直接运行带沙箱标签的工作区目录里的构建产物）。低完整性进程无权写入
%%AppData%%，WebView2 因此建不了数据目录。

处理办法（任选其一）：
  1. 在 PowerShell 中把标签恢复为 Medium，然后重新启动：
       icacls "%s" /setintegritylevel M
  2. 把 exe 复制到普通目录（例如桌面）后再运行。

English: this executable carries a sandbox (Low integrity) label, so the process
cannot write to %%AppData%% and WebView2 cannot start. Run
icacls "%s" /setintegritylevel M, or copy the exe to a normal folder.`

// genericUnwritableDialog 在数据目录不可写、但不是低完整性级别所致时使用。
const genericUnwritableDialog = `请检查该目录的访问权限（包括是否被其他程序占用）以及磁盘剩余空间，然后重试。

English: check the permissions of that folder (including whether another program
holds it) and the free disk space, then try again.`

// webview2DataDirMessage 生成前置检查失败的对话框正文。
//
// lowIntegrity 为 true 时附带「低完整性级别」的原因说明和处理命令，exePath 用于拼出
// icacls 命令；logPath 非空表示启动日志确实在写，可以指给用户。
func webview2DataDirMessage(dir string, err error, lowIntegrity bool, exePath, logPath string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "WebView2 的用户数据目录不可写，HPF Reader 无法继续启动。\n\n目录：%s\n错误：%v\n\n", dir, err)
	if lowIntegrity {
		fmt.Fprintf(&b, lowIntegrityDialogFormat, exePath, exePath)
	} else {
		b.WriteString(genericUnwritableDialog)
	}
	if logPath != "" {
		fmt.Fprintf(&b, "\n\n详情见日志：%s", logPath)
	}
	return b.String()
}
