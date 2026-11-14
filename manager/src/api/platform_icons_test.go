package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
)

func TestPlatformIconUsesDiskCache(t *testing.T) {
	old := bootstrap.GetConfig().StateDir
	t.Cleanup(func() { bootstrap.SetStateDir(old) })
	bootstrap.SetStateDir(t.TempDir())

	path, _ := platformIconPaths("firearm-magazine")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("cached-icon"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/fleet/platforms/icon?item=firearm-magazine", nil)
	PlatformIconHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "cached-icon" {
		t.Fatalf("served the wrong bytes: %q", rec.Body.String())
	}
	if got := rec.Header().Get("X-Platform-Icon-Cache"); got != "hit" {
		t.Fatalf("expected a cache hit, got %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=604800" {
		t.Fatalf("unexpected cache control %q", got)
	}
}

func TestPlatformIconRejectsUnsafeNames(t *testing.T) {
	for _, item := range []string{"../secret", "a/b", "", ".."} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/fleet/platforms/icon?item="+item, nil)
		PlatformIconHandler(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%q should be rejected, got %d", item, rec.Code)
		}
	}
}

func TestPlatformWikiIconName(t *testing.T) {
	cases := map[string]string{
		"barrel":                    "Barrel",
		"heat-exchanger":            "Heat_exchanger",
		"landing-pad-unloading-bay": "Landing_pad_unloading_bay",
		"fluoroketone-cold-barrel":  "Fluoroketone_(cold)_barrel",
	}
	for item, want := range cases {
		if got := platformWikiIconName(item); got != want {
			t.Errorf("%s: got %q, want %q", item, got, want)
		}
	}
}
