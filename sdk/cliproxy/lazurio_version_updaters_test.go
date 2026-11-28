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
// third-party endpoints regardless of configured credentials, so they start
// only when version-updaters is enabled.
func TestLazurioVersionUpdatersFollowConfig(t *testing.T) {
	registry.SetLocalModelCatalogs(true)
	defer registry.SetLocalModelCatalogs(false)

	var manifestHits, xaiHits atomic.Int32
	manifestServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		manifestHits.Add(1)
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte("version: 2.35.0\npath: Antigravity-arm64-mac.zip\n"))
	}))
	defer manifestServer.Close()
	xaiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		xaiHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"1.0.46"}`))
	}))
	defer xaiServer.Close()

	defer misc.OverrideAntigravityHubManifestURLForTest(manifestServer.URL)()
	defer helps.OverrideXAINPMRegistryURLForTest(xaiServer.URL)()
	defer misc.SetAntigravityVersionCacheForTest("", time.Time{})()

	run := func(enabled bool) {
		t.Helper()
		s := &Service{cfg: &config.Config{SDKConfig: config.SDKConfig{ProxyURL: "direct", VersionUpdaters: enabled}}}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s.startModelCatalogUpdaters(ctx)
		deadline := time.Now().Add(2 * time.Second)
		for enabled && (manifestHits.Load() == 0 || xaiHits.Load() == 0) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !enabled {
			time.Sleep(300 * time.Millisecond)
		}
	}

	run(false)
	if got := manifestHits.Load() + xaiHits.Load(); got != 0 {
		t.Fatalf("version updaters disabled by default: got %d requests (antigravity %d, xai %d), want 0", got, manifestHits.Load(), xaiHits.Load())
	}

	run(true)
	if manifestHits.Load() == 0 || xaiHits.Load() == 0 {
		t.Fatalf("version-updaters: true: antigravity %d, xai %d requests, want both > 0", manifestHits.Load(), xaiHits.Load())
	}
}
