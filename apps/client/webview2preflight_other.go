//go:build !windows

package main

// preflightWebView2DataDir 只针对 Windows 的 WebView2；其它平台没有对应的前置检查。
func preflightWebView2DataDir(string) {}
