package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// stderr 不可用时也必须丢掉内容的 writer，模拟双击启动的 GUI 进程：
// 没有 stderr 句柄，往里写只会得到 "The handle is invalid"。
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("The handle is invalid.") }

// 双击启动时 stderr 写不进去；此前用的 io.MultiWriter 会在第一个 writer 出错时直接返回，
// 日志文件一行都落不下。文件是唯一的现场，必须先写、并且不受 stderr 影响。
func TestStartupLogWriterKeepsWritingFileWhenStderrFails(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "startup.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer f.Close() //nolint:errcheck // 只读校验前不能关，退出时无需再管错误

	w := startupLogWriter{file: f, stderr: failingWriter{}}
	for _, line := range []string{"first\n", "second\n"} {
		if n, err := w.Write([]byte(line)); err != nil || n != len(line) {
			t.Fatalf("Write(%q) = %d, %v; want %d, <nil>", line, n, err, len(line))
		}
	}

	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "first\nsecond\n" {
		t.Fatalf("log file content = %q, want %q", got, "first\nsecond\n")
	}
}

// 文件写失败时要如实上报，不能被 stderr 的成功掩盖。
func TestStartupLogWriterReportsFileErrors(t *testing.T) {
	w := startupLogWriter{file: failingWriter{}, stderr: io.Discard}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("expected the file write error to be returned")
	}
}
