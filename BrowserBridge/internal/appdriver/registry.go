package appdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/contracts"
)

const DefaultIdleTimeout = 5 * time.Minute

// CatalogEntry mirrors one app definition from contracts/app-catalog.v1.json.
type CatalogEntry struct {
	AppID                 string            `json:"appId"`
	DisplayName           string            `json:"displayName"`
	BundleIDs             []string          `json:"bundleIds,omitempty"`
	AppPaths              []string          `json:"appPaths,omitempty"`
	DriverType            string            `json:"driverType"`
	DefaultEnabled        bool              `json:"defaultEnabled"`
	UndoTier              UndoTier          `json:"undoTier"`
	SupportsPreview       bool              `json:"supportsPreview"`
	SupportsHostPanel     bool              `json:"supportsHostPanel"`
	SetupMode             string            `json:"setupMode"`
	MinVersion            string            `json:"minVersion,omitempty"`
	RequiresStudioEdition bool              `json:"requiresStudioEdition,omitempty"`
	MCPTransport          *MCPTransportSpec `json:"mcpTransport,omitempty"`
	Custom                bool              `json:"custom,omitempty"`
}

// MCPTransportSpec describes how ExternalMCPProxyDriver connects to a downstream MCP server.
type MCPTransportSpec struct {
	Type          string            `json:"type"` // "stdio" | "streamable_http"
	Command       string            `json:"command,omitempty"`
	Args          []string          `json:"args,omitempty"`
	URL           string            `json:"url,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	HostProbeAddr string            `json:"hostProbeAddr,omitempty"`
}

type catalogFile struct {
	SchemaVersion string         `json:"schemaVersion"`
	Apps          []CatalogEntry `json:"apps"`
}

// LoadDefaultCatalog parses the embedded app-catalog.v1.json.
func LoadDefaultCatalog() ([]CatalogEntry, error) {
	var cf catalogFile
	if err := json.Unmarshal(contracts.AppCatalogV1JSON, &cf); err != nil {
		return nil, fmt.Errorf("parse embedded app catalog: %w", err)
	}
	return cf.Apps, nil
}

// Registry manages registered AppDrivers, enablement state, recent-use ordering, and idle reaping.
type Registry struct {
	mu          sync.RWMutex
	drivers     map[string]AppDriver
	catalog     map[string]CatalogEntry
	enabled     map[string]bool
	lastUsed    map[string]time.Time
	idleTimeout time.Duration
	frontAppID  string
}

// NewRegistry creates a Registry preloaded with the embedded default catalog.
func NewRegistry(idleTimeout time.Duration) *Registry {
	if idleTimeout <= 0 {
		idleTimeout = DefaultIdleTimeout
	}
	r := &Registry{
		drivers:     make(map[string]AppDriver),
		catalog:     make(map[string]CatalogEntry),
		enabled:     make(map[string]bool),
		lastUsed:    make(map[string]time.Time),
		idleTimeout: idleTimeout,
	}
	if entries, err := LoadDefaultCatalog(); err == nil {
		for _, e := range entries {
			r.catalog[e.AppID] = e
			r.enabled[e.AppID] = e.DefaultEnabled
		}
	}
	return r
}

// Register installs or replaces an AppDriver in the registry.
func (r *Registry) Register(d AppDriver) {
	if d == nil || d.AppID() == "" {
		return
	}
	r.mu.Lock()
	r.drivers[d.AppID()] = d
	if _, ok := r.enabled[d.AppID()]; !ok {
		r.enabled[d.AppID()] = false
	}
	r.mu.Unlock()
}

// AddCustomCatalogEntry registers a user-defined external MCP catalog entry.
func (r *Registry) AddCustomCatalogEntry(entry CatalogEntry) {
	entry.Custom = true
	r.mu.Lock()
	r.catalog[entry.AppID] = entry
	if _, ok := r.enabled[entry.AppID]; !ok {
		r.enabled[entry.AppID] = true
	}
	r.mu.Unlock()
}

// SetEnabled toggles enablement for an appId. Disabling immediately requests idle shutdown.
func (r *Registry) SetEnabled(ctx context.Context, appID string, enabled bool) error {
	r.mu.Lock()
	r.enabled[appID] = enabled
	drv := r.drivers[appID]
	r.mu.Unlock()
	if !enabled && drv != nil {
		return drv.ShutdownIdle(ctx)
	}
	return nil
}

// IsEnabled reports whether appID is enabled.
func (r *Registry) IsEnabled(appID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled[appID]
}

// Get returns a registered driver by appID.
func (r *Registry) Get(appID string) (AppDriver, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.drivers[appID]
	return d, ok
}

// CatalogEntry returns catalog metadata for appID if present.
func (r *Registry) CatalogEntry(appID string) (CatalogEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.catalog[appID]
	return e, ok
}

// ListCatalog returns all catalog entries sorted deterministically by AppID.
func (r *Registry) ListCatalog() []CatalogEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CatalogEntry, 0, len(r.catalog))
	for _, e := range r.catalog {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AppID < out[j].AppID })
	return out
}

// EnabledDrivers returns enabled drivers prioritized by: frontmost app, most recently used, then AppID.
func (r *Registry) EnabledDrivers() []AppDriver {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []AppDriver
	for id, d := range r.drivers {
		if r.enabled[id] {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		idI, idJ := out[i].AppID(), out[j].AppID()
		if idI == r.frontAppID && idJ != r.frontAppID {
			return true
		}
		if idJ == r.frontAppID && idI != r.frontAppID {
			return false
		}
		ti, tj := r.lastUsed[idI], r.lastUsed[idJ]
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return idI < idJ
	})
	return out
}

// SetFrontmostBundleID resolves a macOS bundle identifier to a known appId for priority routing.
func (r *Registry) SetFrontmostBundleID(bundleID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frontAppID = ""
	for id, entry := range r.catalog {
		for _, bid := range entry.BundleIDs {
			if bid == bundleID {
				r.frontAppID = id
				return id
			}
		}
	}
	return ""
}

// FrontmostAppID returns the currently detected frontmost catalog appId, or empty string.
func (r *Registry) FrontmostAppID() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.frontAppID
}

// TouchUsage updates last-used timestamp for idle reaper tracking.
func (r *Registry) TouchUsage(appID string) {
	r.mu.Lock()
	r.lastUsed[appID] = time.Now()
	r.mu.Unlock()
}

// ReapIdle shuts down any driver whose last activity exceeds idleTimeout (excluding activeAppID).
func (r *Registry) ReapIdle(ctx context.Context, now time.Time, activeAppID string) int {
	r.mu.RLock()
	var candidates []AppDriver
	for id, drv := range r.drivers {
		if id == activeAppID || id == "browser" {
			continue
		}
		last, ok := r.lastUsed[id]
		if !ok {
			continue
		}
		if now.Sub(last) >= r.idleTimeout {
			candidates = append(candidates, drv)
		}
	}
	r.mu.RUnlock()

	reaped := 0
	for _, drv := range candidates {
		if err := drv.ShutdownIdle(ctx); err == nil {
			reaped++
			r.mu.Lock()
			delete(r.lastUsed, drv.AppID())
			r.mu.Unlock()
		}
	}
	return reaped
}

// StartIdleReaper starts a background ticker that reaps idle downstream drivers until ctx is cancelled.
func (r *Registry) StartIdleReaper(ctx context.Context, activeAppFn func() string) {
	interval := r.idleTimeout / 2
	if interval < 15*time.Second {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				activeID := ""
				if activeAppFn != nil {
					activeID = activeAppFn()
				}
				r.ReapIdle(ctx, now, activeID)
			}
		}
	}()
}

// ShutdownAll gracefully terminates all registered drivers during daemon exit.
func (r *Registry) ShutdownAll(ctx context.Context) {
	r.mu.RLock()
	drivers := make([]AppDriver, 0, len(r.drivers))
	for _, d := range r.drivers {
		drivers = append(drivers, d)
	}
	r.mu.RUnlock()
	for _, d := range drivers {
		_ = d.ShutdownIdle(ctx)
	}
}
