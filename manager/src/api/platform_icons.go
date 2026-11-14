package api

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// Item art changes with a Factorio release, not between requests. Keep the
	// server-side copy for a week and let the browser reuse it for the same period.
	platformIconTTL           = 7 * 24 * time.Hour
	platformIconMaxBytes      = 1 << 20
	platformIconUserAgent     = "factorio-fleet-manager icon-cache"
	platformIconMissingSuffix = "missing.v2"
)

var (
	platformIconItemPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	platformIconClient      = &http.Client{Timeout: 15 * time.Second}
	platformIconFetchSlots  = make(chan struct{}, 4)
	platformIconLocks       sync.Map
)

func validPlatformIconItem(item string) bool {
	return platformIconItemPattern.MatchString(item) && !strings.Contains(item, "..")
}

func platformIconLock(item string) *sync.Mutex {
	value, _ := platformIconLocks.LoadOrStore(item, &sync.Mutex{})
	return value.(*sync.Mutex)
}

func platformIconPaths(item string) (string, string) {
	dir := statePath("icons")
	return filepath.Join(dir, item+".png"), filepath.Join(dir, item+"."+platformIconMissingSuffix)
}

func cachedPlatformIcon(path string) ([]byte, time.Time, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	return data, info.ModTime(), true
}

var platformWikiIconAliases = map[string]string{
	"fluoroketone-cold-barrel": "Fluoroketone_(cold)_barrel",
	"fluoroketone-hot-barrel":  "Fluoroketone_(hot)_barrel",
}

func platformIconCandidates(item string) []string {
	candidates := []string{item}
	for _, alternate := range []string{
		strings.ReplaceAll(item, "_", "-"),
		strings.ReplaceAll(item, "-", "_"),
	} {
		seen := false
		for _, candidate := range candidates {
			if candidate == alternate {
				seen = true
				break
			}
		}
		if !seen {
			candidates = append(candidates, alternate)
		}
	}
	return candidates
}

func platformWikiIconName(item string) string {
	normalized := strings.ReplaceAll(item, "_", "-")
	if alias, known := platformWikiIconAliases[normalized]; known {
		return alias
	}
	parts := strings.Split(normalized, "-")
	for index, part := range parts {
		parts[index] = strings.ToLower(part)
	}
	if parts[0] != "" {
		parts[0] = strings.ToUpper(parts[0][:1]) + parts[0][1:]
	}
	return strings.Join(parts, "_")
}

func fetchPlatformIcon(item string) ([]byte, bool, error) {
	var lastErr error
	sources := []string{}
	for _, candidate := range platformIconCandidates(item) {
		name := candidate
		if name == "stone-wall" || name == "stone_wall" {
			name = "wall"
		}
		sources = append(sources,
			"https://raw.githubusercontent.com/deniszholob/icons-factorio/main/factorio-icons/base/icons/"+name+".png",
			"https://raw.githubusercontent.com/deniszholob/icons-factorio/main/factorio-icons/space-age/icons/"+name+".png",
		)
	}
	for _, candidate := range platformIconCandidates(item) {
		wiki := platformWikiIconName(candidate)
		sources = append(sources, "https://wiki.factorio.com/images/thumb/"+wiki+".png/32px-"+wiki+".png")
	}
	for _, url := range sources {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", platformIconUserAgent)
		req.Header.Set("Accept", "image/png,image/*;q=0.9")
		response, err := platformIconClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if response.StatusCode == http.StatusNotFound {
			response.Body.Close()
			continue
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			lastErr = fmt.Errorf("%s returned %s", url, response.Status)
			continue
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, platformIconMaxBytes))
		response.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if len(data) == 0 {
			lastErr = fmt.Errorf("%s returned an empty image", url)
			continue
		}
		return data, true, nil
	}
	return nil, false, lastErr
}

func writePlatformIcon(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".icon-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		os.Remove(name)
		return err
	}
	if err := temp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func servePlatformIcon(w http.ResponseWriter, r *http.Request, item string, data []byte, modified time.Time, cacheControl string) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, item+".png", modified, bytes.NewReader(data))
}

// PlatformIconHandler serves item icons from a 24-hour on-disk cache. The first request for
// an item fetches it from the Factorio icon set and stores it under the manager's state;
// later requests never touch the upstream. Concurrency is capped so a page full of new
// items does not turn into a burst against the icon host.
func PlatformIconHandler(w http.ResponseWriter, r *http.Request) {
	item := strings.TrimSpace(r.URL.Query().Get("item"))
	if !validPlatformIconItem(item) {
		http.NotFound(w, r)
		return
	}

	pngPath, missingPath := platformIconPaths(item)
	if data, modified, ok := cachedPlatformIcon(pngPath); ok && time.Since(modified) < platformIconTTL {
		w.Header().Set("X-Platform-Icon-Cache", "hit")
		servePlatformIcon(w, r, item, data, modified, "public, max-age=604800")
		return
	}
	if _, modified, ok := cachedPlatformIcon(missingPath); ok && time.Since(modified) < platformIconTTL {
		w.Header().Set("X-Platform-Icon-Cache", "missing")
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}

	lock := platformIconLock(item)
	lock.Lock()
	defer lock.Unlock()

	if data, modified, ok := cachedPlatformIcon(pngPath); ok && time.Since(modified) < platformIconTTL {
		w.Header().Set("X-Platform-Icon-Cache", "hit")
		servePlatformIcon(w, r, item, data, modified, "public, max-age=604800")
		return
	}
	if _, modified, ok := cachedPlatformIcon(missingPath); ok && time.Since(modified) < platformIconTTL {
		w.Header().Set("X-Platform-Icon-Cache", "missing")
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}

	platformIconFetchSlots <- struct{}{}
	data, found, err := fetchPlatformIcon(item)
	<-platformIconFetchSlots

	stale, staleAt, hasStale := cachedPlatformIcon(pngPath)
	if found {
		if writeErr := writePlatformIcon(pngPath, data); writeErr != nil {
			log.Printf("platform icons: could not cache %s: %v", item, writeErr)
		}
		_ = os.Remove(missingPath)
		w.Header().Set("X-Platform-Icon-Cache", "miss")
		servePlatformIcon(w, r, item, data, time.Now().UTC(), "public, max-age=604800")
		return
	}
	if err != nil {
		if hasStale {
			w.Header().Set("X-Platform-Icon-Cache", "stale")
			servePlatformIcon(w, r, item, stale, staleAt, "public, max-age=300")
			return
		}
		log.Printf("platform icons: could not fetch %s: %v", item, err)
		http.Error(w, "icon unavailable", http.StatusBadGateway)
		return
	}

	if hasStale {
		w.Header().Set("X-Platform-Icon-Cache", "stale")
		servePlatformIcon(w, r, item, stale, staleAt, "public, max-age=300")
		return
	}
	if err := writePlatformIcon(missingPath, nil); err != nil {
		log.Printf("platform icons: could not record missing %s: %v", item, err)
	}
	w.Header().Set("X-Platform-Icon-Cache", "missing")
	w.Header().Set("Cache-Control", "no-store")
	http.NotFound(w, r)
}
