package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/api/websocket"
	"github.com/gorilla/mux"
)

type Route struct {
	Name        string
	Method      string
	Pattern     string
	HandlerFunc http.HandlerFunc
	ServerOff   bool // true when the call changes a server's files and the game must be stopped
}

type Routes []Route

func NewRouter() *mux.Router {
	mainRouter := mux.NewRouter().StrictSlash(true)
	mainRouter.Use(RecoverMiddleware)

	// create subrouter for authenticated calls
	subRouter := mainRouter.NewRoute().Subrouter()
	subRouter.Use(RecoverMiddleware)
	subRouter.Use(AuthMiddleware)

	// API subrouter
	// Serves all JSON REST handlers prefixed with /api
	apiRouter := mainRouter.PathPrefix("/api").Subrouter()
	apiRouter.Use(RecoverMiddleware)
	apiRouter.Use(AuthMiddleware)

	// A conversion owns the fleet while it runs: see ConversionLockMiddleware.
	apiRouter.Use(ConversionLockMiddleware)

	// Everything about one server is answered by that server's node, so those routes
	// carry its id: /api/n/{node}/saves/list is nauvis's saves, and the page that
	// shows them is the page the switcher chose. The manager resolves the id to a
	// node and never to a local directory.
	nodeRouter := apiRouter.PathPrefix("/n/{node}").Subrouter()
	nodeRouter.Use(RecoverMiddleware)
	nodeRouter.Use(NodeMiddleware)

	// A server's files are only its own while it is stopped: a mod toggled, a save
	// replaced or a setting written while the game is up is overwritten by the game
	// rather than applied.
	nodeOffRouter := nodeRouter.NewRoute().Subrouter()
	nodeOffRouter.Use(RecoverMiddleware)
	nodeOffRouter.Use(ServerOffMiddleware)

	for _, route := range nodeRoutes {
		target := nodeRouter
		if route.ServerOff {
			target = nodeOffRouter
		}
		target.Methods(route.Method).
			Path(route.Pattern).
			Name(route.Name).
			Handler(route.HandlerFunc)
	}

	for _, route := range fleetRoutes {
		apiRouter.Methods(route.Method).
			Path(route.Pattern).
			Name(route.Name).
			Handler(route.HandlerFunc)
	}

	// The node's route to the manager's own mod files. It is not under /api on purpose: a
	// node has no session, and this is the set the manager already distributes to it.
	mainRouter.Path("/internal/mods/{file}").
		Methods("GET").
		Name("InternalModFile").
		HandlerFunc(InternalModFile)

	// The login handler does not check for authentication.
	mainRouter.Path("/api/login").
		Methods("POST").
		Name("LoginUser").
		HandlerFunc(LoginUser)

	// Route for initializing websocket connection
	// Clients connecting to /ws establish websocket connection by upgrading
	// HTTP session.
	subRouter.Path("/ws").
		Methods("GET").
		Name("Websocket").
		Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			websocket.ServeWs(w, r)
		}))

	// Serves the frontend application from the app directory. Uses a basic file
	// server, and the routes match the ones the React application defines.
	for _, page := range []struct {
		name    string
		pattern string
	}{
		{"Login", "/login"},
		{"Control", "/control"},
		{"Profile", "/profile"},
		{"Logs", "/logs"},
		{"Runtime", "/runtime"},
		{"Servers", "/servers"},
		{"Controls", "/controls"},
		{"Saves", "/saves"},
		{"Mods", "/mods"},
		{"ServerSettings", "/server-settings"},
		{"GameSettings", "/game-settings"},
		{"Research", "/research"},
		{"Console", "/console"},
		{"Logs", "/logs"},
		{"UserManagement", "/user-management"},
		{"Credentials", "/credentials"},
		{"Help", "/help"},
	} {
		page := page

		mainRouter.Path(page.pattern).
			Methods("GET").
			Name(page.name).
			Handler(http.StripPrefix(page.pattern, appFiles()))
	}

	// Old hand-written pages are gone: the React bundle owns /game, /planets and
	// /platforms now, through the redirects in the router.

	// catch all route
	mainRouter.PathPrefix("/").
		Methods("GET").
		Name("Index").
		Handler(appFiles())

	return mainRouter
}

// appFiles serves the interface, and tells every browser to revalidate it.
//
// Go's file server sends Last-Modified and nothing else, and a browser with no Cache-Control
// falls back to guessing how long a file stays good for from how old it is. The interface is
// rebuilt on every deploy, so that guess is how a page keeps running the bundle from before it:
// the page changes, the browser has no reason to look, and nothing on screen says why. "no-cache"
// is revalidate, not "do not store" -- an unchanged file is still a 304.
func appFiles() http.Handler {
	files := http.FileServer(http.Dir("./app/"))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")

		// The React router owns nested paths (/profile/mods, /runtime/planets) that are
		// not files. Serving the index for anything the bundle does not contain is what
		// lets a refresh on those pages work.
		requested := filepath.Join("./app", filepath.Clean("/"+r.URL.Path))
		if info, err := os.Stat(requested); err != nil || info.IsDir() {
			if !strings.HasPrefix(r.URL.Path, "/bundle") && !strings.HasPrefix(r.URL.Path, "/style") {
				r.URL.Path = "/"
			}
		}

		files.ServeHTTP(w, r)
	})
}

// Defines the routes answered by a node, prefixed with /api/n/{node}.
//
// A route reads permission from its handler: handlers wrapped in RequireAdmin answer
// 403 to a non-admin, every other handler is open to any authenticated account. The
// `user` role is therefore read-only by construction.
var nodeRoutes = Routes{
	// Saves — admin only
	{"ListSaves", "GET", "/saves/list", RequireAdmin(ListSaves), false},
	{"DlSave", "GET", "/saves/dl/{save}", RequireAdmin(DLSave), false},
	{"UploadSave", "POST", "/saves/upload", RequireAdmin(UploadSave), false},
	{"RemoveSave", "POST", "/saves/rm/{save}", RequireAdmin(RemoveSave), false},
	{"CreateSave", "POST", "/saves/create/{save}", RequireAdmin(CreateSaveHandler), true},
	{"LoadModsFromSave", "POST", "/saves/mods", RequireAdmin(LoadModsFromSaveHandler), true},
	{"SaveInfo", "GET", "/saves/info/{save}", RequireAdmin(SaveInfoHandler), false},

	// Logs and the Factorio config — admin only
	{"LogTail", "GET", "/log/tail", RequireAdmin(LogTail), false},
	{"LoadConfig", "GET", "/config", RequireAdmin(LoadConfig), false},

	// Server control — admin only
	{"StartServer", "POST", "/server/start", RequireAdmin(StartServer), true},
	{"StopServer", "POST", "/server/stop", RequireAdmin(StopServer), false},
	{"KillServer", "POST", "/server/kill", RequireAdmin(KillServer), false},

	// The console. One command on one server, which is what the Console page drives.

	// Read-only status, needed by every page
	{"RunningServer", "GET", "/server/status", CheckServer, false},
	{"FactorioVersion", "GET", "/server/facVersion", FactorioVersion, false},

	// Server settings — admin only
	{"GetServerSettings", "GET", "/settings", RequireAdmin(GetServerSettings), false},
	{"UpdateServerSettings", "POST", "/settings/update", RequireAdmin(UpdateServerSettings), false},
	{"GetServerSettingsDefaults", "GET", "/settings/defaults", RequireAdmin(GetServerSettingsDefaults), false},

	// Game settings — admin only, and only while the server is stopped: the game
	// holds mod-settings.dat open while it runs
	{"GameSettings", "GET", "/game-settings", RequireAdmin(GameSettingsHandler), false},
	{"SaveGameSettings", "POST", "/game-settings", RequireAdmin(SaveGameSettingsHandler), true},
}

// Defines the routes about the fleet. None of these belong to a single server.
var fleetRoutes = Routes{
	// Profiles: the world state. Reads are open to an authenticated account; anything
	// that creates, switches or deletes a profile is admin-only.
	{"Control", "GET", "/control", ControlHandler, false},
	{"ControlStart", "POST", "/control/start", RequireAdmin(ControlStartHandler), false},
	{"ControlSave", "POST", "/control/save", RequireAdmin(ControlSaveHandler), false},
	{"ControlSaveAndStop", "POST", "/control/save-and-stop", RequireAdmin(ControlSaveAndStopHandler), false},
	{"ControlStop", "POST", "/control/stop", RequireAdmin(ControlStopHandler), false},
	{"ControlKill", "POST", "/control/kill", RequireAdmin(ControlKillHandler), false},

	{"Profiles", "GET", "/profiles", ProfilesHandler, false},
	{"ActiveProfile", "GET", "/profiles/active", ActiveProfileHandler, false},
	{"CreateProfile", "POST", "/profiles", RequireAdmin(CreateProfileHandler), false},
	{"CreateWorldProfile", "POST", "/profiles/world", RequireAdmin(CreateWorldProfileHandler), false},
	{"ImportProfile", "POST", "/profiles/import", RequireAdmin(ImportProfileHandler), false},
	{"ConvertProfile", "POST", "/profiles/{profile}/convert", RequireAdmin(ConvertProfileHandler), false},
	{"ProfileDebug", "GET", "/profiles/{profile}/debug", RequireAdmin(ProfileDebugHandler), false},
	{"ProfileDebugMode", "POST", "/profiles/{profile}/debug/mode", RequireAdmin(ProfileDebugModeHandler), false},
	{"ProfileDebugAction", "POST", "/profiles/{profile}/debug/action", RequireAdmin(ProfileDebugActionHandler), false},
	{"ProfileStatus", "GET", "/profiles/{profile}/status", ProfileStatusHandler, false},
	{"ActivateProfile", "POST", "/profiles/{profile}/activate", RequireAdmin(ActivateProfileHandler), false},
	{"RenameProfile", "POST", "/profiles/{profile}/rename", RequireAdmin(RenameProfileHandler), false},
	{"DeleteProfileChallenge", "POST", "/profiles/{profile}/delete-challenge", RequireAdmin(DeleteChallengeHandler), false},
	{"DeleteProfile", "DELETE", "/profiles/{profile}", RequireAdmin(DeleteProfileHandler), false},
	{"ProfileRuntimeResearch", "GET", "/profiles/{profile}/runtime/research", ProfileRuntimeResearchHandler, false},
	{"ProfileRuntimePlanets", "GET", "/profiles/{profile}/runtime/planets", ProfileRuntimePlanetsHandler, false},
	{"ProfileRuntimePlatforms", "GET", "/profiles/{profile}/runtime/platforms", ProfileRuntimePlatformsHandler, false},
	{"ProfileRuntimePlatform", "GET", "/profiles/{profile}/runtime/platforms/{index}", ProfileRuntimePlatformHandler, false},
	{"ProfileRuntimePlayers", "GET", "/profiles/{profile}/runtime/players", ProfileRuntimePlayersHandler, false},

	// The board and the lifecycle of a named server — admin only for anything that
	// changes one
	{"ListNodes", "GET", "/nodes", ListNodesHandler, false},
	{"NodeStart", "POST", "/nodes/{node}/start", RequireAdmin(NodeStartHandler), false},
	{"NodeStop", "POST", "/nodes/{node}/stop", RequireAdmin(NodeStopHandler), false},
	{"NodeRestart", "POST", "/nodes/{node}/restart", RequireAdmin(NodeRestartHandler), false},
	{"NodeVersion", "POST", "/nodes/{node}/version", RequireAdmin(NodeVersionHandler), false},
	{"FleetSync", "POST", "/fleet/sync", RequireAdmin(SyncHandler), false},

	// The world as one object: the controls act on all six servers, a save is six files,
	// and the settings are one copy they all run.
	{"FleetStart", "POST", "/fleet/start", RequireAdmin(FleetStartHandler), false},
	{"FleetStop", "POST", "/fleet/stop", RequireAdmin(FleetStopHandler), false},
	{"FleetKill", "POST", "/fleet/kill", RequireAdmin(FleetKillHandler), false},
	{"FleetPause", "POST", "/fleet/pause", RequireAdmin(FleetPauseHandler), false},
	// The world's speed: per server, because it is set inside a running game and every
	// server pays for its own.
	{"FleetSpeed", "POST", "/fleet/speed", RequireAdmin(FleetSpeedHandler), false},
	{"FleetLogs", "GET", "/fleet/logs", FleetLogsHandler, false},
	// The platforms, read from the one server that really runs them.
	// The mod's call interface for one instance, so a read needs no save and no probe mod.
	// Not raw Lua: the body names a function the connector publishes. Admin only.
	{"InstanceCall", "POST", "/instances/{instance}/call", RequireAdmin(InstanceCallHandler), false},
	{"InstanceCallRead", "GET", "/instances/{instance}/call", RequireAdmin(InstanceCallGetHandler), false},
	{"FleetPlatforms", "GET", "/fleet/platforms", FleetPlatformsHandler, false},
	// The manager's own copy: every server's meta/cargo/requests, the audit drift, the
	// freshness, and the resync that sends a planet only its difference.
	{"FleetPlatformsDetail", "GET", "/fleet/platforms/detail", PlatformsDetailHandler, false},
	{"FleetPlatformsHub", "GET", "/fleet/platforms/hub", PlatformsHubHandler, false},
	{"FleetPlatformIcon", "GET", "/fleet/platforms/icon", PlatformIconHandler, false},
	{"FleetPlatformsSync", "GET", "/fleet/platforms/sync-status", PlatformsSyncStatusHandler, false},
	{"FleetPlatformsResync", "POST", "/fleet/platforms/resync", RequireAdmin(PlatformsResyncHandler), false},
	{"FleetPlatformsCreate", "POST", "/fleet/platforms/create", RequireAdmin(PlatformsCreateHandler), false},
	{"FleetPlatformsRebuild", "POST", "/fleet/platforms/rebuild", RequireAdmin(PlatformsRebuildHandler), false},
	{"FleetEvents", "GET", "/fleet/events", FleetEventsHandler, false},
	{"FleetResearchUDP", "GET", "/fleet/research-udp", ResearchUpdateHandler, false},

	{"FleetConfig", "GET", "/fleet/config", RequireAdmin(FleetConfigHandler), false},
	{"FleetSettings", "GET", "/fleet/settings", RequireAdmin(FleetSettingsHandler), false},
	{"FleetSettingsSave", "PUT", "/fleet/settings", RequireAdmin(FleetSettingsHandler), false},
	{"FleetSettingsDefaults", "GET", "/fleet/settings/defaults", RequireAdmin(FleetSettingsDefaultsHandler), false},
	{"FleetGameSettings", "GET", "/fleet/game-settings", RequireAdmin(FleetGameSettingsHandler), false},
	{"FleetGameSettingsSave", "PUT", "/fleet/game-settings", RequireAdmin(FleetGameSettingsHandler), false},
	{"FleetGameSettingsChanges", "POST", "/fleet/game-settings", RequireAdmin(FleetGameSettingsHandler), false},
	// The settings reference belongs to the fleet's mod set and is taken by the manager's own
	// game, so it is a fleet route: no node is asked, and none has to exist.
	{"FleetSettingsReference", "GET", "/fleet/settings/reference", RequireAdmin(FleetSettingsReferenceHandler), false},
	{"FleetSettingsReferenceGenerate", "POST", "/fleet/settings/reference", RequireAdmin(FleetSettingsReferenceHandler), false},
	{"FleetDebugChecks", "GET", "/fleet/debug", RequireAdmin(DebugChecksHandler), false},
	{"FleetDebugRun", "POST", "/fleet/debug/{check}", RequireAdmin(DebugRunHandler), false},
	{"LedgerRebuildStatus", "GET", "/fleet/ledger/status", RequireAdmin(ledgerRebuildStatusHandler), false},
	{"LedgerRebuildStart", "POST", "/fleet/ledger/rebuild", RequireAdmin(startLedgerRebuild), false},
	// The Fleet's Factorio version: read it, set it (installing it in the manager and telling
	// every hosted server), and check a typed version for the interface.
	{"FleetVersion", "GET", "/fleet/version", RequireAdmin(FleetVersionHandler), false},
	{"FleetVersionSet", "POST", "/fleet/version", RequireAdmin(FleetVersionHandler), false},
	{"FleetVersionCheck", "GET", "/fleet/version/check", RequireAdmin(FleetVersionCheckHandler), false},

	// A save is one archive holding every server's save and the facts that make them a
	// fleet, not six files somebody keeps in step by hand.
	{"FleetSaves", "GET", "/fleet/saves", FleetSavesHandler, false},
	{"FleetSaveTake", "POST", "/fleet/saves/take", RequireAdmin(TakeFleetSaveHandler), false},
	// One world in, a fleet out: the save is cut down to one surface per server, one
	// server at a time, and written back as <name>_converted.zip.
	{"FleetSaveConvert", "POST", "/fleet/saves/convert", RequireAdmin(ConvertSaveHandler), false},
	// A conversion of a real world runs for tens of minutes: how far it has got, and the
	// ability to stop it, are part of the feature rather than courtesies.
	{"FleetSaveConvertStatus", "GET", "/fleet/saves/convert/status", RequireAdmin(ConvertStatusHandler), false},
	{"FleetSaveConvertCancel", "POST", "/fleet/saves/convert/cancel", RequireAdmin(ConvertCancelHandler), false},
	{"FleetAddresses", "GET", "/fleet/address", FleetAddressesHandler, false},
	{"FleetAddress", "POST", "/fleet/address", RequireAdmin(FleetAddressHandler), false},

	// The instances themselves. The fleet is data now: a custom server, an internal/external
	// switch, and the surfaces each instance owns.
	{"ListInstances", "GET", "/instances", ListInstancesHandler, false},
	{"CreateInstance", "POST", "/instances", RequireAdmin(CreateInstanceHandler), false},
	{"UpdateInstance", "POST", "/instances/{instance}", RequireAdmin(UpdateInstanceHandler), false},
	{"DeleteInstance", "DELETE", "/instances/{instance}", RequireAdmin(DeleteInstanceHandler), false},
	{"FleetSaveDetail", "GET", "/fleet/saves/{save}", FleetSaveDetailHandler, false},
	{"FleetSaveDownload", "GET", "/fleet/saves/{save}/download", FleetSaveDownloadHandler, false},
	{"FleetSaveLoad", "POST", "/fleet/saves/{save}/load", RequireAdmin(LoadFleetSaveHandler), false},
	// The other half of a load: put the fleet's structure/settings back to what the archive
	// says, so a custom world or surface in it has somewhere to be restored.
	{"FleetSaveSettings", "POST", "/fleet/saves/{save}/settings", RequireAdmin(ApplySaveSettingsHandler), false},
	// The manager owns saving: what the world's own saves are, when the last one was, and how
	// often it takes one on its own.
	{"FleetSaveStatus", "GET", "/fleet/save", FleetSaveStatusHandler, false},
	{"FleetSaveNow", "POST", "/fleet/save", RequireAdmin(FleetSaveNowHandler), false},
	{"FleetSaveSchedule", "PUT", "/fleet/save/schedule", RequireAdmin(FleetSaveScheduleHandler), false},
	{"FleetSaveAndStop", "POST", "/fleet/save-and-stop", RequireAdmin(FleetSaveAndStopHandler), false},
	{"FleetSaveMeasure", "POST", "/fleet/saves/{save}/measure", RequireAdmin(MeasureFleetSaveHandler), false},
	{"FleetSaveClean", "POST", "/fleet/saves/{save}/clean", RequireAdmin(CleanFleetSaveHandler), false},
	{"FleetSaveDelete", "DELETE", "/fleet/saves/{save}", RequireAdmin(FleetSaveDeleteHandler), false},
	{"FleetBundle", "POST", "/fleet/saves/bundle", RequireAdmin(BundleHandler), false},
	{"FleetRestore", "POST", "/fleet/saves/restore", RequireAdmin(RestoreHandler), false},

	// Where a body is, and the shared tech tree
	{"Players", "GET", "/players", PlayersHandler, false},
	{"SetPlayerBody", "POST", "/players/{name}/body", RequireAdmin(SetBodyHandler), false},
	{"Research", "GET", "/research", ResearchHandler, false},

	// The fleet's mods. Listing is open, everything that changes the set is admin
	// only — and the fleet owns the set, because no single server knows what the
	// others run.
	{"ListInstalledMods", "GET", "/mods/list", ListInstalledModsHandler, false},
	{"ToggleMod", "POST", "/mods/toggle", RequireAdmin(ModToggleHandler), false},
	{"DeleteMod", "POST", "/mods/delete", RequireAdmin(ModDeleteHandler), false},
	{"DeleteAllMods", "POST", "/mods/delete/all", RequireAdmin(ModDeleteAllHandler), false},
	{"UpdateMod", "POST", "/mods/update", RequireAdmin(ModUpdateHandler), false},
	{"UploadMod", "POST", "/mods/upload", RequireAdmin(ModUploadHandler), false},
	{"DownloadMods", "GET", "/mods/download", ModDownloadHandler, false},

	// The mod portal. Browsing is open within the manager; installing a mod into the
	// fleet's set is not.
	{"ModPortalListAllMods", "GET", "/mods/portal/list", ModPortalListModsHandler, false},
	{"ModPortalGetModInfo", "GET", "/mods/portal/info/{mod}", ModPortalModInfoHandler, false},
	{"ModPortalInstallMod", "POST", "/mods/portal/install", RequireAdmin(ModPortalInstallHandler), false},
	{"ModPortalInstallMultiple", "POST", "/mods/portal/install/multiple", RequireAdmin(ModPortalInstallMultipleHandler), false},

	// Mod packs: a named copy of the fleet's set.
	{"ModPacksList", "GET", "/mods/packs/list", ModPackListHandler, false},
	{"ModPackCreate", "POST", "/mods/packs/create", RequireAdmin(ModPackCreateHandler), false},
	{"ModPackDelete", "POST", "/mods/packs/{modpack}/delete", RequireAdmin(ModPackDeleteHandler), false},
	{"ModPackDownload", "GET", "/mods/packs/{modpack}/download", ModPackDownloadHandler, false},
	{"ModPackLoad", "POST", "/mods/packs/{modpack}/load", RequireAdmin(ModPackLoadHandler), false},
	{"ModPackListMods", "GET", "/mods/packs/{modpack}/list", ModPackModListHandler, false},
	{"ModPackToggleMod", "POST", "/mods/packs/{modpack}/mod/toggle", RequireAdmin(ModPackModToggleHandler), false},
	{"ModPackDeleteMod", "POST", "/mods/packs/{modpack}/mod/delete", RequireAdmin(ModPackModDeleteHandler), false},
	{"ModPackDeleteAllMod", "POST", "/mods/packs/{modpack}/mod/delete/all", RequireAdmin(ModPackModDeleteAllHandler), false},
	{"ModPackUpdateMod", "POST", "/mods/packs/{modpack}/mod/update", RequireAdmin(ModPackModUpdateHandler), false},
	{"ModPackModPortalInstallMod", "POST", "/mods/packs/{modpack}/portal/install", RequireAdmin(ModPackModPortalInstallHandler), false},
	{"ModPackModPortalInstallMultiple", "POST", "/mods/packs/{modpack}/portal/install/multiple", RequireAdmin(ModPackModPortalInstallMultipleHandler), false},

	// Users — admin only, except changing your own password
	{"ListUsers", "GET", "/user/list", RequireAdmin(ListUsers), false},
	{"AddUser", "POST", "/user/add", RequireAdmin(AddUser), false},
	{"RemoveUser", "POST", "/user/remove", RequireAdmin(RemoveUser), false},
	{"ChangePassword", "POST", "/user/password", ChangePassword, false},
	{"StatusUser", "GET", "/user/status", GetCurrentLogin, false},
	{"LogoutUser", "GET", "/logout", LogoutUser, false},

	// Factorio mod portal credentials — admin only. Stored once for the fleet, since
	// the token downloads mods that every server then runs.
	{"CredentialsLogin", "POST", "/credentials/login", RequireAdmin(ModPortalLoginHandler), false},
	{"CredentialsToken", "POST", "/credentials/token", RequireAdmin(ModPortalTokenLoginHandler), false},
	{"CredentialsStatus", "GET", "/credentials/status", RequireAdmin(ModPortalLoginStatusHandler), false},
	{"CredentialsLogout", "GET", "/credentials/logout", RequireAdmin(ModPortalLogoutHandler), false},
}
