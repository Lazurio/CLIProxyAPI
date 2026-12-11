package cliproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/misc"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// Lazurio fork: the Antigravity and xAI client version updaters call
// third-party endpoints regardless of configured credentials, so they run
// only while version-updaters is true, at startup and after a config reload.
func TestLazurioVersionUpdatersFollowConfig(t *testing.T) {
	registry.SetLocalModelCatalogs(true)
	defer registry.SetLocalModelCatalogs(false)

	var manifestHits, xaiHits atomic.Int32
	manifestServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		manifestHits.Add(1)
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte("version: 2.99.0\npath: Antigravity-arm64-mac.zip\n"))
	}))
	defer manifestServer.Close()
	xaiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		xaiHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"1.0.52"}`))
	}))
	defer xaiServer.Close()

	defer misc.OverrideAntigravityHubManifestURLForTest(manifestServer.URL)()
	defer helps.OverrideXAINPMRegistryURLForTest(xaiServer.URL)()
	defer misc.SetAntigravityVersionCacheForTest("", time.Time{})()
	trigger := make(chan struct{}, 1)
	defer misc.SetAntigravityVersionTriggerForTest(trigger)()

	cfgWith := func(enabled bool) *config.Config {
		return &config.Config{SDKConfig: config.SDKConfig{ProxyURL: "direct", VersionUpdaters: enabled}}
	}
	waitHits := func(stage string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for (manifestHits.Load() == 0 || xaiHits.Load() == 0) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if manifestHits.Load() == 0 || xaiHits.Load() == 0 {
			t.Fatalf("%s: antigravity %d, xai %d requests, want both > 0", stage, manifestHits.Load(), xaiHits.Load())
		}
	}
	var s *Service
	reload := func(enabled bool) {
		t.Helper()
		commit := s.commitConfigUpdate(cfgWith(enabled))
		if commit.cfg == nil {
			t.Fatal("config update rejected")
		}
		if !s.applyConfigRuntime(context.Background(), commit, false) {
			t.Fatal("config runtime not applied")
		}
	}

	// Default: nothing is called.
	s = &Service{cfg: cfgWith(false)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.startModelCatalogUpdaters(ctx)
	time.Sleep(300 * time.Millisecond)
	if got := manifestHits.Load() + xaiHits.Load(); got != 0 || s.versionUpdatersRunning() {
		t.Fatalf("disabled at startup: %d requests, running=%v; want 0, false", got, s.versionUpdatersRunning())
	}

	// Reload false -> true starts both updaters.
	reload(true)
	waitHits("reload to true")
	if !s.versionUpdatersRunning() {
		t.Fatal("reload to true: updaters not running")
	}
	// A hit only means the request arrived; wait until both responses are read
	// and cached before stopping, or the stop could cancel the refresh.
	deadline := time.Now().Add(2 * time.Second)
	for (misc.AntigravityLatestVersion() != "2.99.0" || helps.GetXAIClientVersion() != "1.0.52") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if a, x := misc.AntigravityLatestVersion(), helps.GetXAIClientVersion(); a != "2.99.0" || x != "1.0.52" {
		t.Fatalf("reload to true: cached versions antigravity %q, xai %q; want the fetched 2.99.0 and 1.0.52", a, x)
	}

	// Reload true -> false stops them: a trigger no longer refreshes.
	reload(false)
	if s.versionUpdatersRunning() {
		t.Fatal("reload to false: updaters still running")
	}
	// Stopping ends further calls only. The fetched xAI version stays until the
	// process restarts; the fetched Antigravity version stays until its six-hour
	// cache expires, then the built-in fallback applies. Both fetched values
	// differ from the built-in fallbacks (2.39.0, 1.0.46).
	if got := misc.AntigravityLatestVersion(); got != "2.99.0" {
		t.Fatalf("after stop: AntigravityLatestVersion() = %q, want the fetched %q", got, "2.99.0")
	}
	if got := helps.GetXAIClientVersion(); got != "1.0.52" {
		t.Fatalf("after stop: GetXAIClientVersion() = %q, want the fetched %q", got, "1.0.52")
	}
	time.Sleep(100 * time.Millisecond)
	before := manifestHits.Load()
	trigger <- struct{}{}
	time.Sleep(300 * time.Millisecond)
	if got := manifestHits.Load(); got != before {
		t.Fatalf("reload to false: antigravity refreshed after stop (%d -> %d requests)", before, got)
	}

	// Enabled at startup also starts them.
	manifestHits.Store(0)
	xaiHits.Store(0)
	started := &Service{cfg: cfgWith(true)}
	firstCtx, firstCancel := context.WithCancel(context.Background())
	started.startModelCatalogUpdaters(firstCtx)
	waitHits("enabled at startup")

	// The same Service started again after its first lifetime ended restarts
	// the updaters under the new lifetime.
	firstCancel()
	time.Sleep(100 * time.Millisecond)
	manifestHits.Store(0)
	xaiHits.Store(0)
	secondCtx, secondCancel := context.WithCancel(context.Background())
	defer secondCancel()
	started.startModelCatalogUpdaters(secondCtx)
	waitHits("second lifetime of the same service")
	if !started.versionUpdatersRunning() {
		t.Fatal("second lifetime: updaters not running")
	}
}
