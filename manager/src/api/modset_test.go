package api

import (
	"archive/zip"
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenFactorioServerManager/factorio-server-manager/bootstrap"
	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// The fleet's set survives a restart, which is the point of keeping it on disk: the
// manager is the only thing that knows what the whole stack runs, and a manager that
// forgot would reinstall or lose mods on every deploy.
func TestModSetRoundTrips(t *testing.T) {
	withStateDir(t)

	set := ModSet{Mods: []FleetMod{
		{Name: "server-connector-mod", Version: "0.7.0", URL: "https://example.invalid/x.zip", Enabled: true},
		{Name: "other-mod", Version: "1.2.3", Enabled: false},
	}}

	if err := saveModSet(set); err != nil {
		t.Fatalf("saving failed: %v", err)
	}

	got := loadModSet()
	if len(got.Mods) != 2 {
		t.Fatalf("read back %d mods, want 2", len(got.Mods))
	}

	// Sorted on the way out, so the file's order does not depend on who added what
	// first.
	if got.Mods[0].Name != "other-mod" || got.Mods[1].Name != "server-connector-mod" {
		t.Errorf("the set came back in an unexpected order: %+v", got.Mods)
	}
	if got.Mods[1].URL != "https://example.invalid/x.zip" || !got.Mods[1].Enabled {
		t.Errorf("the set lost a field: %+v", got.Mods[1])
	}
}

func TestUnreadableModSetIsIgnored(t *testing.T) {
	withStateDir(t)

	if err := os.WriteFile(profilePath(fleetSetFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if set := loadModSet(); len(set.Mods) != 0 {
		t.Errorf("a corrupt set produced %+v, want none", set.Mods)
	}
}

// A pack keeps the set it was created from, so loading it later is exact.
func TestModPacksRoundTrip(t *testing.T) {
	withStateDir(t)

	packs := PackList{Packs: []ModPack{{
		Name:     "vanilla-ish",
		Contents: ModSet{Mods: []FleetMod{{Name: "server-connector-mod", Version: "0.7.0", Enabled: true}}},
	}}}

	if err := saveModPacks(packs); err != nil {
		t.Fatalf("saving failed: %v", err)
	}

	pack, found := findPack("vanilla-ish")
	if !found {
		t.Fatal("the pack did not come back")
	}
	if len(pack.Contents.Mods) != 1 || pack.Contents.Mods[0].Name != "server-connector-mod" {
		t.Errorf("the pack lost its contents: %+v", pack.Contents)
	}
}

// An uploaded zip's own info.json decides the mod's name and version, not the file
// name: the game loads what is inside, so trusting the name would add a mod the
// servers cannot then find.
func TestReadModZipTrustsTheArchive(t *testing.T) {
	archive := buildModZip(t, `{"name":"real-name","version":"9.9.9","title":"Real","author":"Someone","factorio_version":"2.1"}`)

	name, version, info, err := readModZip(archive)
	if err != nil {
		t.Fatalf("reading the zip failed: %v", err)
	}

	if name != "real-name" || version != "9.9.9" {
		t.Errorf("read %s %s, want real-name 9.9.9", name, version)
	}
	if info.Title != "Real" || info.Author != "Someone" {
		t.Errorf("lost the details: %+v", info)
	}
}

func TestReadModZipRefusesWhatIsNotAMod(t *testing.T) {
	withoutInfo := buildZip(t, map[string]string{"other.txt": "hello"})
	unnamed := buildZip(t, map[string]string{"x/info.json": `{"version":"1.0.0"}`})

	for name, raw := range map[string][]byte{
		"not a zip":    []byte("plainly not a zip"),
		"no info.json": withoutInfo,
		"unnamed mod":  unnamed,
	} {
		if _, _, _, err := readModZip(raw); err == nil {
			t.Errorf("%s was accepted as a mod", name)
		}
	}
}

func TestSplitModFileName(t *testing.T) {
	cases := map[string][2]string{
		"belt-balancer_1.2.3.zip":   {"belt-balancer", "1.2.3"},
		"my_mod_0.1.0.zip":          {"my_mod", "0.1.0"},
		"nounderscore.zip":          {"nounderscore", ""},
		"odd_name_with_parts_2.zip": {"odd_name_with_parts", "2"},
	}

	for input, want := range cases {
		name, version := splitModFileName(input)
		if name != want[0] || version != want[1] {
			t.Errorf("%s split into %s/%s, want %s/%s", input, name, version, want[0], want[1])
		}
	}
}

// Both planets' growth counts, on top of the best bar the manager can see.
//
// This is the arithmetic the feature rests on: science produced on a planet is real
// work by real labs, so two planets on the same technology both count. Taking the
// furthest-along planet's *growth* and ignoring the other's would quietly discard a
// planet's production.
//
// The starting point is the best single bar rather than a sum of them, because a
// manager has no history when it starts: summing whole bars that already contain what
// the fleet did together is how a bar reaches 100% that nobody researched.
func TestResearchSumsGrowthOnTopOfTheBestBar(t *testing.T) {
	merger := newMerger()
	order := []string{"nauvis", "vulcanus"}

	first := map[string]nodes.Research{
		"nauvis":   {Current: "t", Progress: 0.25},
		"vulcanus": {Current: "t", Progress: 0.10},
	}
	merger.chooseCurrent(first, order)
	merger.bank(first, order)

	if merger.current != "t" {
		t.Fatalf("the fleet is on %q, want t", merger.current)
	}
	if got := merger.shared["t"]; math.Abs(got-0.25) > 0.0001 {
		t.Fatalf("the bar started at %v, want the best single bar 0.25", got)
	}

	// A goes 25% -> 40% and B goes 10% -> 45%. Both deltas are the fleet's work.
	second := map[string]nodes.Research{
		"vulcanus": {Current: "t", Progress: 0.45},
		"nauvis":   {Current: "t", Progress: 0.40},
	}
	merger.bank(second, order)

	if got := merger.shared["t"]; math.Abs(got-0.75) > 0.0001 {
		t.Fatalf("bar is %v, want 0.25 + 0.15 + 0.35 = 0.75 (best bar, then both deltas)", got)
	}
}

// After a restart the manager has seen nobody before, so it takes the best bar it can
// see and invents no contribution from it. Counting a full bar as fresh science is
// how a technology nobody researched gets marked finished.
func TestResearchTakesTheBestBarOnFirstSight(t *testing.T) {
	merger := newMerger()

	readings := map[string]nodes.Research{
		"nauvis":   {Current: "t", Progress: 0.40},
		"vulcanus": {Current: "t", Progress: 0.15},
	}

	merger.chooseCurrent(readings, []string{"nauvis", "vulcanus"})
	merger.bank(readings, []string{"nauvis", "vulcanus"})

	if got := merger.shared["t"]; math.Abs(got-0.40) > 0.0001 {
		t.Fatalf("first sight produced %v, want the best bar at 0.40", got)
	}

	// From there, growth is a contribution.
	later := map[string]nodes.Research{
		"nauvis":   {Current: "t", Progress: 0.45},
		"vulcanus": {Current: "t", Progress: 0.25},
	}

	merger.bank(later, []string{"nauvis", "vulcanus"})

	if got := merger.shared["t"]; math.Abs(got-0.55) > 0.0001 {
		t.Fatalf("after both grew the bar is %v, want 0.40 + 0.05 + 0.10 = 0.55", got)
	}
}

// A server below the shared value has lost nothing: its own work was counted when it
// was produced, and the manager has since written a higher value into it. What it
// must not do is subtract.
func TestResearchNeverCountsBackwards(t *testing.T) {
	merger := newMerger()
	merger.current = "t"
	merger.shared["t"] = 0.40
	merger.pushed["nauvis"] = map[string]float64{"t": 0.40}

	merger.bank(map[string]nodes.Research{"nauvis": {Current: "t", Progress: 0.10}}, []string{"nauvis"})

	if got := merger.shared["t"]; math.Abs(got-0.40) > 0.0001 {
		t.Fatalf("a server behind the shared value moved it to %v, want it left at 0.40", got)
	}
}

// A technology anyone has finished is finished everywhere, and stops being what the
// fleet is on. The union of the servers' own lists is what records it; finish closes
// the current technology once the manager knows.
func TestResearchMovesOnWhenATechnologyIsDone(t *testing.T) {
	merger := newMerger()
	merger.current = "t"
	merger.shared["t"] = 1.10

	// Somebody researched it, which is the only thing that can say so.
	merger.done["t"] = true

	if !merger.finish() {
		t.Fatal("a finished technology was left as the fleet's current one")
	}
	if merger.current != "" {
		t.Errorf("the fleet is still on %q after it finished", merger.current)
	}
	if _, held := merger.shared["t"]; held {
		t.Errorf("the finished technology kept %v of progress", merger.shared["t"])
	}
	if !merger.done["t"] {
		t.Error("the record that it is finished was lost")
	}
}

// A full bar finishes a technology even before a server reports it done, and one
// still in progress is left alone.
func TestResearchFinishesOnlyOnACompleteBar(t *testing.T) {
	merger := newMerger()
	merger.current = "t"
	merger.shared["t"] = 0.99

	if merger.finish() {
		t.Fatal("a technology at 0.99 was closed")
	}

	merger.shared["t"] = 1.0
	if !merger.finish() {
		t.Fatal("a technology at a full bar was not closed")
	}
}

// newMerger is an empty merger, the same one the poller works on.
func newMerger() researchMerger {
	return researchMerger{
		shared:  map[string]float64{},
		pushed:  map[string]map[string]float64{},
		known:   map[string]map[string]bool{},
		done:    map[string]bool{},
		written: map[string]string{},
	}
}

// withStateDir points the manager's own state at a temporary directory, so a test
// never writes beside a real installation.
func withStateDir(t *testing.T) {
	t.Helper()

	previous := bootstrap.GetConfig()
	previousRoot := profile.Root()
	dir := t.TempDir()
	bootstrap.SetStateDir(dir)
	profile.SetRoot(filepath.Join(dir, "profiles"))

	if _, err := profile.Create("default", profile.Defaults{}); err != nil {
		t.Fatalf("could not create the test profile: %v", err)
	}
	if err := profile.Activate("default"); err != nil {
		t.Fatalf("could not activate the test profile: %v", err)
	}
	paths, err := profile.Active()
	if err != nil {
		t.Fatalf("could not read the test profile: %v", err)
	}
	setCurrentProfile(paths)

	t.Cleanup(func() {
		bootstrap.SetStateDir(previous.StateDir)
		profile.SetRoot(previousRoot)
		setCurrentProfile(profile.Paths{})
	})
}

// buildModZip makes an archive shaped like a real mod: one top-level directory
// holding info.json.
func buildModZip(t *testing.T, info string) []byte {
	t.Helper()

	return buildZip(t, map[string]string{"mod/info.json": info})
}

func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)

	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return buffer.Bytes()
}

// The connector is pinned to one build. A local copy of a different version must
// never be handed out under the pinned name: that is how a node fetched a 0.36.19
// archive as 0.36.20 and Factorio went on running the old build.
func TestLocalModArchiveRequiresExactVersion(t *testing.T) {
	withStateDir(t)

	dir := activeProfile().ModsDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	old := filepath.Join(dir, "server-connector-mod_0.36.19.zip")
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := localModArchive("server-connector-mod", "0.36.20"); got != "" {
		t.Errorf("a different version was offered as the exact build: %q", got)
	}

	exact := filepath.Join(dir, "server-connector-mod_0.36.20.zip")
	if err := os.WriteFile(exact, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := localModArchive("server-connector-mod", "0.36.20"); got != "server-connector-mod_0.36.20.zip" {
		t.Errorf("the exact build was not found: %q", got)
	}
}
