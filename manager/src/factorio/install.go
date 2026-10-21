package factorio

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Installing a build of the game on demand.
//
// The manager used to carry one baked build, which made the version a property of the image
// and a stack variable that only fed the nodes. A fleet's world and its client move together,
// so the version is now a fleet setting chosen in the interface: the manager downloads the
// build it needs into its own state, and the nodes are told the same version.

const downloadURL = "https://www.factorio.com/get-download/%s/headless/linux64"

// The versions Factorio publishes are dotted numbers. Keeping the rule here is what makes the
// value safe in a path and in a download URL.
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

var installMu sync.Mutex

// ValidVersion reports whether the string names a release.
func ValidVersion(version string) bool {
	return versionPattern.MatchString(version)
}

// Installed reports whether a directory holds a usable game.
func Installed(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "bin", "x64", "factorio"))
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

type availability struct {
	exists  bool
	checked time.Time
}

var (
	availabilityMu    sync.Mutex
	availabilityKnown = map[string]availability{}
)

// VersionExists asks Factorio's download service whether it has a build. It is a HEAD, and the
// answer is cached: the interface asks as somebody types, and six keystrokes should not be six
// round trips to the release server.
func VersionExists(version string) (bool, error) {
	if !ValidVersion(version) {
		return false, fmt.Errorf("%q is not a version (expected something like 2.1.23)", version)
	}

	availabilityMu.Lock()
	known, seen := availabilityKnown[version]
	availabilityMu.Unlock()
	if seen && time.Since(known.checked) < 10*time.Minute {
		return known.exists, nil
	}

	client := &http.Client{Timeout: 15 * time.Second}
	response, err := client.Head(fmt.Sprintf(downloadURL, version))
	if err != nil {
		return false, err
	}
	defer response.Body.Close()

	// The download endpoint redirects to the release file; Go follows that, so a build that
	// exists comes back 200 and one that does not comes back 404.
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		availabilityMu.Lock()
		availabilityKnown[version] = availability{exists: true, checked: time.Now()}
		availabilityMu.Unlock()
		return true, nil
	case response.StatusCode == http.StatusNotFound:
		availabilityMu.Lock()
		availabilityKnown[version] = availability{exists: false, checked: time.Now()}
		availabilityMu.Unlock()
		return false, nil
	default:
		return false, fmt.Errorf("the release server answered %s", response.Status)
	}
}

// EnsureInstall returns a directory holding the build, downloading and unpacking it if it is
// not there. Progress is where a long first download says so.
func EnsureInstall(version, root string, progress func(format string, args ...any)) (string, error) {
	if !ValidVersion(version) {
		return "", fmt.Errorf("%q is not a version (expected something like 2.1.23)", version)
	}

	installMu.Lock()
	defer installMu.Unlock()

	target := filepath.Join(root, version)
	if Installed(target) {
		return target, nil
	}

	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("could not make the version directory: %w", err)
	}

	// Built beside the target and moved into place, so an interrupted download never leaves a
	// half a game that looks installed.
	work := filepath.Join(root, "."+version+".tmp")
	tarball := filepath.Join(root, "."+version+".tar.xz")
	_ = os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	defer os.Remove(tarball)

	if progress != nil {
		progress("downloading Factorio %s", version)
	}

	url := fmt.Sprintf(downloadURL, version)
	download := exec.Command("curl", "-fsSL", "--retry", "3", "-o", tarball, url)
	if output, err := download.CombinedOutput(); err != nil {
		return "", fmt.Errorf("could not download Factorio %s: %v (%s)",
			version, err, strings.TrimSpace(string(output)))
	}

	if progress != nil {
		progress("unpacking Factorio %s", version)
	}

	extract := exec.Command("tar", "-xJf", tarball, "-C", work, "--strip-components=1")
	if output, err := extract.CombinedOutput(); err != nil {
		return "", fmt.Errorf("could not unpack Factorio %s: %v (%s)",
			version, err, strings.TrimSpace(string(output)))
	}

	if !Installed(work) {
		return "", fmt.Errorf("the download of %s did not contain bin/x64/factorio", version)
	}

	_ = os.RemoveAll(target)
	if err := os.Rename(work, target); err != nil {
		return "", fmt.Errorf("could not move Factorio %s into place: %w", version, err)
	}

	if progress != nil {
		progress("Factorio %s is installed", version)
	}
	return target, nil
}
