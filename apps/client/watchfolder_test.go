package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWatchFolderConfigAndScan(t *testing.T) {
	dataDir := t.TempDir()
	watchDir := t.TempDir()

	svc := NewLibraryService()
	svc.dir = dataDir

	// 写入一本有效 txt 与一个不支持的 .tmp 文件
	if err := os.WriteFile(filepath.Join(watchDir, "sample.txt"), []byte("hello watch folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(watchDir, "ignore.tmp"), []byte("temp"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := svc.SetWatchFolder(watchDir, true)
	if err != nil {
		t.Fatalf("SetWatchFolder failed: %v", err)
	}
	if !cfg.Enabled || cfg.Path != watchDir {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	// SetWatchFolder 启用后已自动扫描一次，sample.txt 应已入库
	books := svc.ListBooks()
	if len(books) != 1 || books[0].Title != "sample" {
		t.Fatalf("expected 1 imported book, got %+v", books)
	}

	// 重复扫描应按内容哈希去重，不新增
	n, err := svc.ScanWatchFolderNow()
	if err != nil {
		t.Fatalf("ScanWatchFolderNow failed: %v", err)
	}
	if n != 0 {
		t.Fatalf("expected 0 newly imported on duplicate scan, got %d", n)
	}

	// 新增第二本书后再次扫描
	if err := os.WriteFile(filepath.Join(watchDir, "second.txt"), []byte("second book content"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err = svc.ScanWatchFolderNow()
	if err != nil {
		t.Fatalf("second ScanWatchFolderNow failed: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 newly imported, got %d", n)
	}
}
