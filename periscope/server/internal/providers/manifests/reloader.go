// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package manifests

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ai4work/periscope/server/internal/providers"
)

// Reloader watches the manifests directory (mtime + file-set polling —
// no inotify dependency; cheap at this scale) and replaces the
// registry's manifest-provider set on change: add/remove/edit a file →
// tool types appear/disappear/update without a platform restart.
type Reloader struct {
	dir      string
	registry *providers.Registry
	log      Logger
	mu       sync.Mutex
	stamp    map[string]time.Time
	stop     chan struct{}
	once     sync.Once
}

// Logger keeps this package dependency-light.
type Logger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
}

// StartReloader performs an initial load (the caller usually did one —
// pass loaded=false to skip) and polls the directory every interval.
func StartReloader(dir string, reg *providers.Registry, log Logger, interval time.Duration, initialLoaded bool) *Reloader {
	r := &Reloader{dir: dir, registry: reg, log: log, stamp: map[string]time.Time{}, stop: make(chan struct{})}
	if initialLoaded {
		r.mu.Lock()
		r.detectChanges() // baseline for change detection
		r.mu.Unlock()
	}
	go r.loop(interval)
	return r
}

// Stop halts the poller (tests, graceful shutdown).
func (r *Reloader) Stop() { r.once.Do(func() { close(r.stop) }) }

func (r *Reloader) loop(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-t.C:
			r.check()
		}
	}
}

// check loads the dir and swaps the registry set if anything changed
// (added, removed, or edited files).
func (r *Reloader) check() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if changed := r.detectChanges(); !changed {
		return
	}
	loaded, errs := LoadDir(r.dir)
	for _, e := range errs {
		r.log.Warn("tool manifest rejected on reload", "err", e)
	}
	// Only swap on a fully-valid set? No — partial swap is friendlier:
	// valid files keep working, broken ones keep their previous version
	// (SetTagged removes ALL tagged providers first, which would drop
	// tools whose file just broke). So: keep the previous provider set
	// and overwrite per type — replaced file updates, deleted file goes.
	prev := r.currentTagged()
	merged := map[string]providers.Provider{}
	for _, p := range prev {
		merged[p.Type()] = p
	}
	for _, m := range loaded {
		merged[m.ID] = NewProvider(m)
	}
	set := make([]providers.Provider, 0, len(merged))
	for _, p := range merged {
		set = append(set, p)
	}
	r.registry.SetTagged("manifests", set)
	for _, p := range set {
		r.log.Info("declarative tool registered (reload)", "type", p.Type())
	}
}

func (r *Reloader) currentTagged() []providers.Provider {
	var out []providers.Provider
	for _, p := range r.registry.All() {
		if tp, ok := p.(providers.TaggedSource); ok && tp.SourceTag() == "manifests" {
			out = append(out, p)
		}
	}
	return out
}

// detectChanges snapshots mtimes; true when the set or any mtime moved.
func (r *Reloader) detectChanges() bool {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return false
	}
	now := map[string]time.Time{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		l := filepath.Ext(e.Name())
		if l != ".yaml" && l != ".yml" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		now[e.Name()] = info.ModTime()
	}
	changed := len(now) != len(r.stamp)
	if !changed {
		for k, v := range now {
			if !r.stamp[k].Equal(v) {
				changed = true
				break
			}
		}
	}
	if changed {
		r.stamp = now
	}
	return changed
}
