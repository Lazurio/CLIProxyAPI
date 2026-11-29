package cliproxy

import (
	"context"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	sdkAuth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// Lazurio fork: the Antigravity and xAI client version updaters call
// third-party endpoints at startup and every few hours, whether or not a
// credential of that provider is configured. They run only while
// version-updaters is true, and a config reload starts or stops them.

type versionUpdaterState struct {
	mu      sync.Mutex
	base    context.Context
	cancel  context.CancelFunc
	running bool
}

// versionUpdaterStates is keyed by *Service so that the upstream Service
// struct stays unchanged.
var versionUpdaterStates sync.Map

func (s *Service) versionUpdaters() *versionUpdaterState {
	state, _ := versionUpdaterStates.LoadOrStore(s, &versionUpdaterState{})
	return state.(*versionUpdaterState)
}

// syncVersionUpdaters starts the version updaters when cfg enables them and
// they are not running, and stops them when cfg disables them. base is the
// service run context; startup passes it, a reload passes nil and reuses it.
// Stopping ends further requests only: a fetched xAI version stays in use until
// the process restarts, a fetched Antigravity version until its six-hour cache
// expires; with nothing fetched, the built-in fallbacks are used.
func (s *Service) syncVersionUpdaters(base context.Context, cfg *config.Config) {
	if s == nil {
		return
	}
	state := s.versionUpdaters()
	state.mu.Lock()
	defer state.mu.Unlock()
	want := cfg != nil && cfg.VersionUpdaters
	// A new service lifetime (startup after an earlier run) replaces the base;
	// whatever ran under the previous one is stopped first, so it restarts below.
	// A running pair whose lifetime has ended is stopped, too.
	if state.running && ((base != nil && base != state.base) || !want || state.base == nil || state.base.Err() != nil) {
		state.cancel()
		state.cancel = nil
		state.running = false
	}
	if base != nil {
		state.base = base
	}
	if !want || state.running || state.base == nil || state.base.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(state.base)
	executor.StartXAIVersionUpdater(ctx, cfg.ProxyURL)
	sdkAuth.StartAntigravityVersionUpdaterWithProxyProvider(ctx, s.antigravityVersionProxyURL)
	state.cancel = cancel
	state.running = true
}

// versionUpdatersRunning reports whether this service's version updaters run.
func (s *Service) versionUpdatersRunning() bool {
	if s == nil {
		return false
	}
	state := s.versionUpdaters()
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.running
}
