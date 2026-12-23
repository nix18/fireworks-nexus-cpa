package plugin

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"fireworks-nexus-cpa/internal/config"
)

var authWatchDebounce = time.Second

type authWatch struct {
	dir     string
	watcher *fsnotify.Watcher
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (w *authWatch) close() {
	w.once.Do(func() {
		close(w.stop)
		_ = w.watcher.Close()
	})
	<-w.done
}

func (m *Manager) syncAuthWatch(ctx context.Context, cfg config.Config) {
	if m.bridge == nil {
		return
	}
	if !cfg.Configured() {
		m.stopAuthWatch()
		return
	}
	dir := m.authDirectory(ctx)
	if dir == "" {
		return
	}
	m.authWatchMu.Lock()
	current := m.authWatch
	m.authWatchMu.Unlock()
	if current != nil && strings.EqualFold(current.dir, dir) {
		return
	}
	m.stopAuthWatch()
	watcher, err := fsnotify.NewWatcher()
	if err == nil {
		if err = watcher.Add(dir); err != nil {
			_ = watcher.Close()
		}
	}
	if err != nil {
		_ = m.bridge.Log("warn", "fireworks-nexus credential watch unavailable", map[string]any{"error": err.Error()})
		return
	}
	w := &authWatch{dir: dir, watcher: watcher, stop: make(chan struct{}), done: make(chan struct{})}
	m.authWatchMu.Lock()
	m.authWatch = w
	m.authWatchMu.Unlock()
	go m.runAuthWatch(w)
}

func (m *Manager) stopAuthWatch() {
	m.authWatchMu.Lock()
	w := m.authWatch
	m.authWatch = nil
	m.authWatchMu.Unlock()
	if w != nil {
		w.close()
	}
}

func (m *Manager) authDirectory(ctx context.Context) string {
	entries, err := m.bridge.AuthList(ctx)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if path := strings.TrimSpace(entry.Path); entryIsOurs(entry) && filepath.IsAbs(path) {
			return filepath.Dir(path)
		}
	}
	return ""
}

func (m *Manager) runAuthWatch(w *authWatch) {
	defer close(w.done)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-w.stop:
			return
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			removed := event.Has(fsnotify.Remove) || event.Has(fsnotify.Rename)
			if removed && strings.EqualFold(filepath.Ext(event.Name), ".json") {
				timer.Reset(authWatchDebounce)
			}
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			_ = m.bridge.Log("warn", "fireworks-nexus credential watch error", map[string]any{"error": err.Error()})
			timer.Reset(authWatchDebounce)
		case <-timer.C:
			if !m.restoreDeletedCredentials() {
				timer.Reset(authWatchDebounce)
			}
		}
	}
}

func (m *Manager) restoreDeletedCredentials() bool {
	if !m.lifeMu.TryLock() {
		return false
	}
	defer m.lifeMu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			_ = m.bridge.Log("error", "credential watch panicked", nil)
		}
	}()
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()
	if !cfg.Configured() {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), registerRefreshTimeout)
	defer cancel()
	if err := m.maintainAuthRecords(ctx, cfg); err != nil {
		_ = m.bridge.Log("warn", "fireworks-nexus credential watch failed", map[string]any{"error": err.Error()})
	}
	return true
}
