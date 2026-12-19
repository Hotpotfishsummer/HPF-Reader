package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// WatchFolderConfig 描述本地监听文件夹配置（持久化到 <dataDir>/watch-folder.json）。
type WatchFolderConfig struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
}

var watchSupportedExts = map[string]bool{
	".epub": true,
	".pdf":  true,
	".txt":  true,
	".mobi": true,
	".azw3": true,
	".fb2":  true,
	".cbz":  true,
}

type watchState struct {
	mu      sync.Mutex
	cfg     WatchFolderConfig
	seen    map[string]int64 // path -> last known size (stability check)
	started bool
	stopCh  chan struct{}
}

func (s *LibraryService) watchConfigPath() (string, error) {
	if _, err := s.indexPath(); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "watch-folder.json"), nil
}

func (s *LibraryService) loadWatchConfig() WatchFolderConfig {
	p, err := s.watchConfigPath()
	if err != nil {
		return WatchFolderConfig{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return WatchFolderConfig{}
	}
	var cfg WatchFolderConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return WatchFolderConfig{}
	}
	cfg.Path = strings.TrimSpace(cfg.Path)
	return cfg
}

func (s *LibraryService) saveWatchConfig(cfg WatchFolderConfig) error {
	p, err := s.watchConfigPath()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, raw, 0o644)
}

// startWatchLoop 在 attach 后启动轻量轮询（每 4 秒扫描一次，仅在启用时真正读目录）。
func (s *LibraryService) startWatchLoop() {
	s.watch.mu.Lock()
	if s.watch.started {
		s.watch.mu.Unlock()
		return
	}
	s.watch.cfg = s.loadWatchConfig()
	s.watch.seen = map[string]int64{}
	s.watch.stopCh = make(chan struct{})
	s.watch.started = true
	stopCh := s.watch.stopCh
	s.watch.mu.Unlock()

	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.watch.mu.Lock()
				cfg := s.watch.cfg
				s.watch.mu.Unlock()
				if !cfg.Enabled || cfg.Path == "" {
					continue
				}
				if n, err := s.scanWatchDir(cfg.Path, true); err != nil {
					log.Printf("[watch-folder] scan %s failed: %v", cfg.Path, err)
				} else if n > 0 {
					log.Printf("[watch-folder] auto-imported %d book(s) from %s", n, cfg.Path)
				}
			}
		}
	}()
}

// GetWatchFolder 返回当前监听文件夹配置。
func (s *LibraryService) GetWatchFolder() WatchFolderConfig {
	s.watch.mu.Lock()
	defer s.watch.mu.Unlock()
	if !s.watch.started {
		s.watch.cfg = s.loadWatchConfig()
	}
	return s.watch.cfg
}

// SetWatchFolder 更新并持久化监听文件夹配置；启用时会立即触发一次扫描。
func (s *LibraryService) SetWatchFolder(path string, enabled bool) (WatchFolderConfig, error) {
	cleaned := strings.TrimSpace(path)
	if cleaned != "" {
		st, err := os.Stat(cleaned)
		if err != nil {
			return WatchFolderConfig{}, err
		}
		if !st.IsDir() {
			return WatchFolderConfig{}, errors.New("watch path must be a directory")
		}
	}
	if enabled && cleaned == "" {
		return WatchFolderConfig{}, errors.New("please select a folder before enabling watch")
	}

	cfg := WatchFolderConfig{Enabled: enabled, Path: cleaned}
	if err := s.saveWatchConfig(cfg); err != nil {
		return WatchFolderConfig{}, err
	}

	s.watch.mu.Lock()
	s.watch.cfg = cfg
	s.watch.seen = map[string]int64{}
	s.watch.mu.Unlock()

	if cfg.Enabled && cfg.Path != "" {
		_, _ = s.scanWatchDir(cfg.Path, false)
	}
	return cfg, nil
}

// SelectWatchFolderWithDialog 打开原生文件夹选择框并返回选中路径（取消返回空串）。
func (s *LibraryService) SelectWatchFolderWithDialog() (string, error) {
	if s.app == nil {
		return "", errors.New("application not attached")
	}
	path, err := s.app.Dialog.OpenFile().
		SetTitle("选择自动监听书库文件夹").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	return path, nil
}

// ScanWatchFolderNow 立即扫描已配置的监听文件夹，返回本次新入库的书籍数。
func (s *LibraryService) ScanWatchFolderNow() (int, error) {
	cfg := s.GetWatchFolder()
	if cfg.Path == "" {
		return 0, errors.New("watch folder is not configured")
	}
	return s.scanWatchDir(cfg.Path, false)
}

// scanWatchDir 扫描目录并导入支持的电子书格式；requireStable=true 时要求文件大小在相邻两次扫描间稳定，避免导入正在写入的半截文件。
func (s *LibraryService) scanWatchDir(dir string, requireStable bool) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}

	s.mu.RLock()
	beforeCount := len(s.index.Books)
	s.mu.RUnlock()

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if !watchSupportedExts[ext] {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.Size() <= 0 {
			continue
		}

		if requireStable {
			s.watch.mu.Lock()
			if s.watch.seen == nil {
				s.watch.seen = map[string]int64{}
			}
			prev, ok := s.watch.seen[fullPath]
			s.watch.seen[fullPath] = info.Size()
			s.watch.mu.Unlock()
			if !ok || prev != info.Size() {
				// 首次发现或大小仍在变化，等下个周期再导入
				continue
			}
		}

		if _, err := s.ImportBook(fullPath); err != nil {
			log.Printf("[watch-folder] import %s skipped: %v", fullPath, err)
		}
	}

	s.mu.RLock()
	afterCount := len(s.index.Books)
	s.mu.RUnlock()
	if afterCount > beforeCount {
		return afterCount - beforeCount, nil
	}
	return 0, nil
}
