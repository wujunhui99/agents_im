package routes

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
)

// DefaultDebounce is the quiet period applied to filesystem events before a
// reload runs. ConfigMap volume updates and editors often emit bursts of events.
const DefaultDebounce = time.Second

// ManagerOptions configures the live route-table manager.
type ManagerOptions struct {
	// Path is the routes YAML file (GATEWAY_ROUTES_FILE, default /config/routes.yaml).
	Path string
	// Options are the shared runtime registries the table compiles against.
	Options Options
	// Debounce overrides DefaultDebounce (tests use a short value).
	Debounce time.Duration
	// Logger defaults to the standard library logger.
	Logger *log.Logger
}

// ManagerStats is a snapshot of the live table plus reload counters.
type ManagerStats struct {
	Version    int
	Total      int
	RPC        int
	Handler    int
	Success    uint64
	Failure    uint64
	LoadedAt   time.Time
	ConfigPath string
}

// Manager owns the atomic route table and reload lifecycle: initial fail-fast
// load, fsnotify + debounce hot reload, and SIGHUP-triggered reload. A failed
// reload keeps the previous table live.
type Manager struct {
	path     string
	options  Options
	debounce time.Duration
	logger   *log.Logger

	limiters *LimiterStore
	current  atomic.Pointer[Table]
	reloadMu sync.Mutex

	success  atomic.Uint64
	failure  atomic.Uint64
	loadedAt atomic.Int64 // unix nanoseconds of the last successful load
}

// NewManager performs the initial load. A missing or invalid file is fatal for
// the caller: the gateway must not start with an unknown routing table.
func NewManager(opts ManagerOptions) (*Manager, error) {
	path := strings.TrimSpace(opts.Path)
	if path == "" {
		return nil, fmt.Errorf("routes file path is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	debounce := opts.Debounce
	if debounce <= 0 {
		debounce = DefaultDebounce
	}
	manager := &Manager{
		path:     path,
		options:  opts.Options,
		debounce: debounce,
		logger:   logger,
		limiters: NewLimiterStore(),
	}
	manager.options.Limiters = manager.limiters

	table, err := LoadTable(path, manager.options)
	if err != nil {
		recordReload(false)
		manager.failure.Add(1)
		return nil, fmt.Errorf("load gateway routes %s: %w", path, err)
	}
	manager.publish(table)
	return manager, nil
}

// LoadTable reads, validates and compiles one route-table version.
func LoadTable(path string, opts Options) (*Table, error) {
	cfg, err := LoadFile(path)
	if err != nil {
		return nil, err
	}
	return validateTable(cfg, opts)
}

// NewStaticTable compiles an already-parsed route config without a file
// watcher. Domain services use it to host their own HTTP adapter; the edge
// gateway keeps the hot-reloading Manager.
func NewStaticTable(cfg *Config, opts Options) (*Table, error) {
	return validateTable(cfg, opts)
}

// Path reports the watched routes file.
func (m *Manager) Path() string { return m.path }

// Current returns the live table (never nil after a successful NewManager).
func (m *Manager) Current() *Table {
	if m == nil {
		return nil
	}
	return m.current.Load()
}

// Stats snapshots the live table and reload counters.
func (m *Manager) Stats() ManagerStats {
	if m == nil {
		return ManagerStats{}
	}
	stats := ManagerStats{
		Success:    m.success.Load(),
		Failure:    m.failure.Load(),
		ConfigPath: m.path,
	}
	if table := m.Current(); table != nil {
		tableStats := table.Stats()
		stats.Version = tableStats.Version
		stats.Total = tableStats.Total
		stats.RPC = tableStats.RPC
		stats.Handler = tableStats.Handler
	}
	if nanos := m.loadedAt.Load(); nanos > 0 {
		stats.LoadedAt = time.Unix(0, nanos)
	}
	return stats
}

// Reload compiles the file and swaps the table in only on success.
func (m *Manager) Reload() error {
	if m == nil {
		return fmt.Errorf("routes manager is nil")
	}
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()

	table, err := LoadTable(m.path, m.options)
	if err != nil {
		recordReload(false)
		m.failure.Add(1)
		current := 0
		if live := m.Current(); live != nil {
			current = live.Version
		}
		m.logger.Printf("gateway routes reload failed; keeping version %d: %v", current, err)
		return err
	}
	m.publish(table)
	return nil
}

func (m *Manager) publish(table *Table) {
	m.current.Store(table)
	m.loadedAt.Store(time.Now().UnixNano())
	recordReload(true)
	setConfigVersion(table.Version)
	m.success.Add(1)
	stats := table.Stats()
	m.logger.Printf("gateway routes loaded version=%d file=%s total=%d rpc=%d handler=%d",
		stats.Version, m.path, stats.Total, stats.RPC, stats.Handler)
}

// ServeHTTP dispatches against the live table with a last-resort panic guard.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Preserve the go-zero rest MaxBytes default the HTTP face used to enforce.
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	}
	table := m.Current()
	if table == nil {
		response.WriteJSON(w, http.StatusServiceUnavailable,
			string(apperror.CodeServiceUnavailable), "gateway routes are not loaded", nil)
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			m.logger.Printf("gateway routes panic serving %s %s: %v", r.Method, r.URL.Path, recovered)
			response.WriteJSON(w, http.StatusInternalServerError,
				string(apperror.CodeInternal), "internal server error", nil)
		}
	}()
	table.ServeHTTP(w, r)
}

// Run watches the routes file and handles SIGHUP until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		m.logger.Printf("gateway routes watcher unavailable (SIGHUP reload still works): %v", err)
		watcher = nil
	} else {
		defer watcher.Close()
		dir := filepath.Dir(m.path)
		if err := watcher.Add(dir); err != nil {
			m.logger.Printf("gateway routes watcher cannot watch %s (SIGHUP reload still works): %v", dir, err)
			_ = watcher.Close()
			watcher = nil
		}
	}

	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)
	defer signal.Stop(sighup)

	base := filepath.Base(m.path)
	var timer *time.Timer
	stopTimer := func() {
		if timer == nil {
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer = nil
	}
	defer stopTimer()

	for {
		var events <-chan fsnotify.Event
		var errors <-chan error
		if watcher != nil {
			events = watcher.Events
			errors = watcher.Errors
		}
		var fired <-chan time.Time
		if timer != nil {
			fired = timer.C
		}

		select {
		case <-ctx.Done():
			return
		case <-sighup:
			m.logger.Printf("gateway routes SIGHUP received, reloading %s", m.path)
			_ = m.Reload()
		case event, ok := <-events:
			if !ok {
				watcher = nil
				continue
			}
			if !relevantRouteEvent(base, event) {
				continue
			}
			if timer == nil {
				timer = time.NewTimer(m.debounce)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(m.debounce)
			}
		case err, ok := <-errors:
			if !ok {
				continue
			}
			m.logger.Printf("gateway routes watcher error: %v", err)
		case <-fired:
			timer = nil
			_ = m.Reload()
		}
	}
}

// relevantRouteEvent filters configmap/editor noise. K8s atomic ConfigMap
// updates swap the "..data" symlink, so names starting with ".." are relevant.
func relevantRouteEvent(base string, event fsnotify.Event) bool {
	name := filepath.Base(event.Name)
	if name != base && !strings.HasPrefix(name, "..") {
		return false
	}
	return event.Has(fsnotify.Create) || event.Has(fsnotify.Write) ||
		event.Has(fsnotify.Rename) || event.Has(fsnotify.Remove) || event.Has(fsnotify.Chmod)
}
