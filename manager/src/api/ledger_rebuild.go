package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Ledger rebuild.
//
// The active profile's ledger is rebuilt by starting one copied save at a time, reading
// the connector platforms through the Server Manager Debug Mod's RCON Lua operation, and
// killing the process without saving. Space is read for every planet; each planet is read
// for its own side. The debug mod is the execution channel; the manager owns what the dump
// means, and the temporary saves are copies.
//
// RCON rather than the live UDP interface is deliberate here. The live caller retries
// forever by design; a rebuild is a bounded operation and must be able to report that a
// node is not ready instead of hanging behind a silent UDP socket.

var ledgerRebuild = struct {
	sync.Mutex
	running bool
	stage   string
	error   string
	at      time.Time
	details []string
}{}

type ledgerRebuildReply struct {
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details,omitempty"`
}

func setRebuildStage(stage string) {
	ledgerRebuild.Lock()
	ledgerRebuild.stage = stage
	ledgerRebuild.Unlock()
}

func noteRebuild(format string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(format, args...)
	log.Printf("ledger rebuild: %s", line)

	ledgerRebuild.Lock()
	ledgerRebuild.details = append(ledgerRebuild.details, line)
	if len(ledgerRebuild.details) > 200 {
		ledgerRebuild.details = ledgerRebuild.details[len(ledgerRebuild.details)-200:]
	}
	ledgerRebuild.Unlock()
}

// ledgerDumpLua is sent to the Server Manager Debug Mod through its RCON Lua
// operation. It is deliberately generic game API work: the manager owns the decision to
// rebuild the ledger, the debug mod owns reaching into the game. The two placeholders are
// replaced with a quoted role and a Lua array of planet ids before it is sent.
const ledgerDumpLua = `
local role = __ROLE__
local targets = __TARGETS__
local SPACE_ICON = "[space-location=solar-system-edge]"
local function cap(id) return id:sub(1,1):upper() .. id:sub(2) end
local function quality_name(value)
  if value == nil then return "normal" end
  local ok, name = pcall(function() return value.name end)
  if ok and type(name) == "string" and name ~= "" then return name end
  return "normal"
end
local function source_name(value)
  if value == nil then return nil end
  if type(value) == "string" then return value end
  local ok, name = pcall(function() return value.name end)
  if ok and type(name) == "string" then return name end
end
local function find_platform(planet)
  local names
  if role == "planet" then
    names = {"~Space Platforms", "Space Platforms"}
  else
    local named = cap(planet)
    names = {
      "~[planet=" .. planet .. "] " .. named .. " Hub",
      "[planet=" .. planet .. "] " .. named .. " Hub",
    }
  end
  for _, platform in pairs(game.forces.player.platforms or {}) do
    for _, name in ipairs(names) do
      if platform.name == name then return platform end
    end
  end
end
local function hub_inventory(hub)
  if not hub or not hub.valid then return nil end
  for _, key in ipairs({"cargo_unit", "cargo_landing_pad", "hub", "main", "chest"}) do
    local value = defines.inventory[key]
    if value then
      local ok, inventory = pcall(function() return hub.get_inventory(value) end)
      if ok and inventory then return inventory end
    end
  end
  for _, value in pairs(defines.inventory) do
    local ok, inventory = pcall(function() return hub.get_inventory(value) end)
    if ok and inventory then return inventory end
  end
end
local function cargo_of(platform)
  local out = {}
  local inventory = hub_inventory(platform.hub)
  if not inventory then return out end
  for index = 1, #inventory do
    local stack = inventory[index]
    if stack and stack.valid_for_read and stack.count > 0 then
      out[#out + 1] = {item = stack.name, quality = quality_name(stack.quality), count = stack.count}
    end
  end
  return out
end
local function request_point(hub)
  if not hub or not hub.valid then return nil end
  for _, value in pairs(defines.logistic_member_index) do
    local ok, point = pcall(function() return hub.get_logistic_point(value) end)
    if ok and point then return point end
  end
end
local function read_section(point, names)
  if not point then return {} end
  for _, section in pairs(point.sections or {}) do
    if section.is_manual then
      for _, name in ipairs(names) do
        if section.group == name then
          local out = {}
          for _, filter in pairs(section.filters or {}) do
            local value = filter and filter.value
            local count = tonumber(filter and filter.min) or 0
            if value and value.name and count > 0 then
              out[#out + 1] = {
                item = value.name,
                quality = quality_name(value.quality),
                count = count,
                max_count = tonumber(filter.max) or count,
                request_from = source_name(filter.request_from),
                import_from = source_name(filter.import_from),
                minimum_delivery_count = filter.minimum_delivery_count,
              }
            end
          end
          return out
        end
      end
    end
  end
  return {}
end
local function group_names(planet)
  if role == "planet" then
    return {"~Incoming (Space to Planet)", "Incoming (Space to Planet)"},
      {"~Outgoing (Planet to Space)", "Outgoing (Planet to Space)"},
      {"~Buffer", "Buffer"}
  end
  local named = cap(planet)
  return {"~" .. SPACE_ICON .. " Space to [planet=" .. planet .. "] " .. named, SPACE_ICON .. " Space to [planet=" .. planet .. "] " .. named},
    {"~[planet=" .. planet .. "] " .. named .. " to " .. SPACE_ICON .. " Space", "[planet=" .. planet .. "] " .. named .. " to " .. SPACE_ICON .. " Space"},
    {"~[planet=" .. planet .. "] " .. named .. " Buffer", "[planet=" .. planet .. "] " .. named .. " Buffer"}
end
local platforms = {}
for _, planet in ipairs(targets) do
  local state = {planet = planet, role = role, exists = false, hub = false, clock = 0,
    has_cargo = true, has_requests = true, cargo = {}, incoming = {}, outgoing = {}, buffer = {}, bay_seq = 0}
  local platform = find_platform(planet)
  if platform then
    state.exists = true
    state.hub = platform.hub ~= nil and platform.hub.valid
    if state.hub then
      state.cargo = cargo_of(platform)
      local point = request_point(platform.hub)
      local incoming, outgoing, buffer = group_names(planet)
      state.incoming = read_section(point, incoming)
      state.outgoing = read_section(point, outgoing)
      state.buffer = read_section(point, buffer)
    end
  end
  platforms[#platforms + 1] = state
end
return helpers.table_to_json({platforms = platforms})
`

func luaPlanetList(planets []string) string {
	parts := make([]string, 0, len(planets))
	for _, planet := range planets {
		parts = append(parts, strconv.Quote(planet))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// readConnectorStatesViaDebug asks the debug mod, over RCON, to dump the connector
// platforms the ledger needs. The debug mod is the RCON tool; the connector's live UDP
// interface is not involved.
func readConnectorStatesViaDebug(node nodes.Node, role string, planets []string) (map[string]connectorState, error) {
	code := strings.ReplaceAll(ledgerDumpLua, "__ROLE__", strconv.Quote(role))
	code = strings.ReplaceAll(code, "__TARGETS__", luaPlanetList(planets))

	raw, err := debugModCall(node, "probe", "lua", map[string]any{"code": code})
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%s returned no debug RPC output", node.ID)
	}

	var rpc struct {
		OK     bool   `json:"ok"`
		Result string `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(strings.NewReader(raw)).Decode(&rpc); err != nil {
		return nil, fmt.Errorf("read debug RPC: %w", err)
	}
	if !rpc.OK {
		if rpc.Error != "" {
			return nil, fmt.Errorf("debug mod refused the dump: %s", rpc.Error)
		}
		return nil, fmt.Errorf("debug mod refused the dump")
	}

	var dump struct {
		Platforms []connectorState `json:"platforms"`
	}
	if err := json.NewDecoder(strings.NewReader(rpc.Result)).Decode(&dump); err != nil {
		return nil, fmt.Errorf("read debug dump: %w", err)
	}
	if len(dump.Platforms) == 0 {
		return nil, fmt.Errorf("%s returned no platform states", node.ID)
	}

	states := make(map[string]connectorState, len(dump.Platforms))
	for _, state := range dump.Platforms {
		if state.Planet == "" {
			return nil, fmt.Errorf("%s returned a platform without a planet", node.ID)
		}
		states[state.Planet] = state
	}
	return states, nil
}

func connectorStateStats(states map[string]connectorState) (planets int, cargo int64, requests int) {
	for _, state := range states {
		planets++
		for _, item := range state.Cargo {
			if item.Count > 0 {
				cargo += item.Count
			}
		}
		requests += len(state.Incoming) + len(state.Outgoing) + len(state.Buffer) + len(state.Pad)
	}
	return planets, cargo, requests
}

func startLedgerRebuild(w http.ResponseWriter, r *http.Request) {
	if id := firstRunningHosted(); id != "" {
		fail(w, http.StatusConflict, "%s is running; stop the profile before rebuilding the ledger", id)
		return
	}

	ledgerRebuild.Lock()
	if ledgerRebuild.running {
		ledgerRebuild.Unlock()
		fail(w, http.StatusConflict, "a ledger rebuild is already running")
		return
	}
	ledgerRebuild.running = true
	ledgerRebuild.stage = "starting"
	ledgerRebuild.error = ""
	ledgerRebuild.at = time.Now().UTC()
	ledgerRebuild.details = nil
	ledgerRebuild.Unlock()

	noteRebuild("Rebuild requested.")
	safego.Go("ledger rebuild", runLedgerRebuild)
	WriteResponse(w, ledgerRebuildReply{
		Status:  "warn",
		Summary: "Ledger rebuild started; the profile is stopped and no temporary save will be kept.",
	})
}

func ledgerRebuildState() ledgerRebuildReply {
	ledgerRebuild.Lock()
	defer ledgerRebuild.Unlock()
	status := "ok"
	if ledgerRebuild.running {
		status = "warn"
	}
	if ledgerRebuild.error != "" {
		status = "error"
	}
	summary := ledgerRebuild.stage
	if ledgerRebuild.error != "" {
		summary = ledgerRebuild.error
	}
	return ledgerRebuildReply{
		Status:  status,
		Summary: summary,
		Details: append([]string(nil), ledgerRebuild.details...),
	}
}

func runLedgerRebuild() {
	defer func() {
		ledgerRebuild.Lock()
		ledgerRebuild.running = false
		ledgerRebuild.Unlock()
	}()

	active := activeProfile()
	if active.Dir == "" {
		setRebuildError("no active profile")
		return
	}

	setRebuildStage("preparing")
	noteRebuild("Active profile: %s.", active.Name)

	// Keep the old database as a recovery point. A failed rebuild restores it.
	old := ledgerPath()
	backup := old + ".pre-rebuild"
	ledgerClose()
	if _, err := os.Stat(old); err == nil {
		_ = os.Remove(backup)
		if err := os.Rename(old, backup); err != nil {
			setRebuildError("could not preserve the old ledger: " + err.Error())
			return
		}
		noteRebuild("Previous ledger preserved as %s.", filepath.Base(backup))
	}
	_ = os.Remove(old + "-wal")
	_ = os.Remove(old + "-shm")
	if _, err := ledgerOpen(); err != nil {
		setRebuildError("could not create a fresh ledger: " + err.Error())
		restoreLedgerBackup(backup)
		return
	}

	setRebuildStage("space")
	spaceStates := map[string]connectorState{}
	planetStates := map[string]connectorState{}
	space, hasSpace := spaceInstance()
	if hasSpace {
		state, err := rebuildOne(space, nil)
		if err != nil {
			setRebuildError("space: " + err.Error())
			restoreLedgerBackup(backup)
			return
		}
		planets, cargo, requests := connectorStateStats(state)
		noteRebuild("space: read %d planet state(s), %d cargo unit(s), %d request(s).", planets, cargo, requests)
		// The space reading, kept for the build: counts come from the least of the two sides
		// and this is the only moment a hub is a source.
		spaceStates = state
		for _, planet := range ledgerExpectedPlanets() {
			if err := ledgerApplyState(state[planet]); err != nil {
				setRebuildError("space " + planet + ": " + err.Error())
				restoreLedgerBackup(backup)
				return
			}
		}
		noteRebuild("space: ledger state applied.")
	} else {
		noteRebuild("No space instance; reading the planet sides only.")
	}

	for _, node := range registry.Hosted() {
		if node.Kind != "planet" {
			continue
		}
		setRebuildStage(node.ID)
		state, err := rebuildOne(node, []string{node.ID})
		if err != nil {
			setRebuildError(node.ID + ": " + err.Error())
			restoreLedgerBackup(backup)
			return
		}
		planetStates[node.ID] = state[node.ID]
		if err := ledgerApplyState(state[node.ID]); err != nil {
			setRebuildError(node.ID + ": " + err.Error())
			restoreLedgerBackup(backup)
			return
		}
		noteRebuild("%s: ledger state applied.", node.ID)
	}

	// Both sides have been read and applied; now build what the ledger actually says, from
	// the least side per item and the highest level per technology. This is the only moment
	// a hub is a source.
	ledgerBuildFromStates(spaceStates, planetStates)

	if err := ledgerCheckpoint(); err != nil {
		noteRebuild("Ledger checkpoint failed: %v", err)
	} else {
		noteRebuild("Ledger checkpointed.")
	}
	setRebuildStage("complete")
	noteRebuild("Rebuild complete.")
	_ = os.Remove(backup)
	log.Printf("ledger: rebuilt %s from temporary connector reads", active.Name)
}

func setRebuildError(message string) {
	ledgerRebuild.Lock()
	ledgerRebuild.stage = "failed"
	ledgerRebuild.error = message
	ledgerRebuild.Unlock()
	noteRebuild("Failed: %s", message)
}

func restoreLedgerBackup(backup string) {
	ledgerClose()
	_ = os.Remove(ledgerPath())
	_ = os.Remove(ledgerPath() + "-wal")
	_ = os.Remove(ledgerPath() + "-shm")
	if _, err := os.Stat(backup); err == nil {
		if err := os.Rename(backup, ledgerPath()); err != nil {
			log.Printf("ledger rebuild: could not restore %s: %v", backup, err)
		}
	}
}

// rebuildOne starts a copy of one node's save, reads the requested connector states and
// kills the process. It returns a map keyed by planet so the space side can be read once.
func rebuildOne(node nodes.Node, planets []string) (map[string]connectorState, error) {
	if node.External {
		return nil, fmt.Errorf("external instances cannot be rebuilt")
	}
	copyName := node.ID + ".ledger-rebuild.zip"
	source := filepath.Join(profileSavesDir(), node.ID+".zip")
	target := filepath.Join(profileSavesDir(), copyName)
	noteRebuild("%s: copying temporary save.", node.ID)
	if err := copyLedgerSave(source, target); err != nil {
		return nil, fmt.Errorf("copy save: %w", err)
	}
	defer os.Remove(target)

	noteRebuild("%s: launching temporary server.", node.ID)
	if err := registry.Post(node, "/start", map[string]string{"save": copyName}, nil, nodes.LifecycleTimeout); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	defer func() {
		_ = registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout)
		waitForNotRunning(node, 30*time.Second)
		noteRebuild("%s: temporary server stopped.", node.ID)
	}()
	noteRebuild("%s: temporary server started; waiting for connector.", node.ID)

	// A save can open tick-paused; the pause endpoint uses its bootstrap RCON fallback
	// exactly as a normal start does. No save is written after this.
	_ = registry.Post(node, "/pause", map[string]bool{"paused": false}, nil, nodes.WriteTimeout)

	// The node API returns once the process is started, not once RCON is listening.
	// Poll the debug mod's RCON Lua operation until the game answers.
	targets := planets
	if targets == nil {
		targets = ledgerExpectedPlanets()
	}
	role := "planet"
	if node.Kind == "space" {
		role = "space"
	}
	noteRebuild("%s: reading connector through the debug mod RCON.", node.ID)
	var last error
	for attempt := 0; attempt < 30; attempt++ {
		time.Sleep(time.Second)
		states, err := readConnectorStatesViaDebug(node, role, targets)
		if err == nil {
			missing := ""
			for _, planet := range targets {
				if _, found := states[planet]; !found {
					missing = planet
					break
				}
			}
			if missing == "" {
				noteRebuild("%s: connector answered over RCON.", node.ID)
				return states, nil
			}
			err = fmt.Errorf("connector state did not include %s", missing)
		}
		last = err
		if attempt == 0 || (attempt+1)%5 == 0 {
			noteRebuild("%s: connector not ready (attempt %d/30): %v", node.ID, attempt+1, last)
		}
	}
	return nil, fmt.Errorf("connector state did not answer over RCON: %v", last)
}

// ledgerBuildFromStates is the one moment a hub is a source: the ledger is being created, so
// there is nothing yet to be authoritative. Counts come from the side that has the least of
// each item -- a side that has shipped some away is the honest reading, and one holding a
// surplus is the drifted one -- and a technology's level from the highest any planet reports.
//
// From here on the ledger is the authority and both hubs are corrected to it.
func ledgerBuildFromStates(space map[string]connectorState, planets map[string]connectorState) {
	built := 0
	for planet, planetState := range planets {
		spaceState, known := space[planet]
		planetCargo := planetState.Cargo
		spaceCargo := platformItemList{}
		if known {
			spaceCargo = spaceState.Cargo
		}
		if len(planetCargo) > 0 || len(spaceCargo) > 0 {
			ledgerBuildCargoFromLeast(planet, planetCargo, spaceCargo)
			built++
		}
	}
	if built > 0 {
		ledgerLogf("BUILT: ledger created from %d planet(s). Action: the ledger is the authority from now on", built)
	}
}

func waitForNotRunning(node nodes.Node, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if health, err := registry.Health(node); err != nil || !health.Running {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func copyLedgerSave(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := out.ReadFrom(in); err != nil {
		return err
	}
	return out.Sync()
}

// ledgerRebuildStatusHandler is the small poll the Debug page uses while a rebuild is in
// flight.
func ledgerRebuildStatusHandler(w http.ResponseWriter, r *http.Request) {
	WriteResponse(w, ledgerRebuildState())
}
