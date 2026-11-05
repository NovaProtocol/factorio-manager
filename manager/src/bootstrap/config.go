package bootstrap

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/gorilla/securecookie"
	"github.com/jessevdk/go-flags"
)

// The manager's own settings.
//
// Everything about *one server* is gone from here: no game directory, no binary,
// no RCON port, no game password. Those are a node's business now, and the manager
// reaches them over HTTP. What is left is what the manager is: the interface's own
// address, the accounts that may use it, where its own state lives, and the list of
// servers it manages.

type Flags struct {
	ConfFile    string `long:"conf" default:"./conf.json" description:"Location of the manager's config file." env:"FSM_CONF"`
	ServerIP    string `long:"host" default:"0.0.0.0" description:"IP for the interface to listen on." env:"FSM_SERVER_IP"`
	ServerPort  string `long:"port" default:"80" description:"Port for the interface." env:"FSM_PORT"`
	StateDir    string `long:"state" default:"./fsm-data" description:"Where the manager keeps its own state." env:"FSM_STATE_DIR"`
	ProfileRoot string `long:"profile-root" default:"/data/profile" description:"Where world profiles live." env:"PROFILE_ROOT"`
	MaxUploadMB int64  `long:"max-upload" default:"20" description:"Maximum upload size in MB." env:"FSM_MAX_UPLOAD"`
	PollSeconds int    `long:"poll-seconds" default:"5" description:"How often every node is polled." env:"POLL_SECONDS"`
}

type Config struct {
	StateDir            string       `json:"state_dir,omitempty"`
	ProfileRoot         string       `json:"profile_root,omitempty"`
	ServerIP            string       `json:"server_ip,omitempty"`
	ServerPort          string       `json:"server_port,omitempty"`
	MaxUploadSize       int64        `json:"max_upload_size,omitempty"`
	CookieEncryptionKey string       `json:"cookie_encryption_key,omitempty"`
	Username            string       `json:"username,omitempty"`
	Password            string       `json:"password,omitempty"`
	SQLiteDatabaseFile  string       `json:"sq_lite_database_file,omitempty"`
	DatabaseFile        string       `json:"database_file,omitempty"`
	CredentialsFile     string       `json:"factorio_credentials_file,omitempty"`
	LogFile             string       `json:"log_file,omitempty"`
	Secure              bool         `json:"secure"`
	PollSeconds         int          `json:"poll_seconds,omitempty"`
	ConsoleCacheSize    int          `json:"console_cache_size,omitempty"` // lines kept for a console page that connects late
	ConfFile            string       `json:"-"`
	Nodes               []nodes.Node `json:"-"`
	// NodeMaster is where a new internal instance is provisioned. Empty means this manager
	// hosts nothing new, and the interface says so rather than pretending.
	NodeMaster string `json:"-"`
}

var instantiated = Config{
	Secure:           true,
	PollSeconds:      5,
	ConsoleCacheSize: 25,
}

func NewConfig(args []string) Config {
	var opts Flags
	parser := flags.NewParser(&opts, flags.Default|flags.IgnoreUnknown)

	if _, err := parser.ParseArgs(args); err != nil {
		if flagsErr, ok := err.(flags.ErrorType); ok && flagsErr == flags.ErrHelp {
			os.Exit(0)
		}
		os.Exit(1)
	}

	instantiated.mapFlags(opts)
	instantiated.loadServerConfig()
	instantiated.NodeMaster = os.Getenv("NODE_MASTER")
	instantiated.loadNodes()

	return instantiated
}

func GetConfig() Config {
	return instantiated
}

// SetStateDir points the manager's own state, and everything under it, somewhere
// else, and re-derives the paths that hang off it. Tests use it so a run never
// writes beside a real installation.
func SetStateDir(dir string) {
	instantiated.StateDir = dir
	instantiated.SQLiteDatabaseFile = ""
	instantiated.CredentialsFile = ""
	instantiated.LogFile = ""
	instantiated.derivePaths()
}

// SetProfileRoot points the world profiles somewhere else. Tests use it with the state
// directory so a run never touches /data.
func SetProfileRoot(dir string) {
	instantiated.ProfileRoot = dir
}

// loadNodes reads the topology.
//
// It comes from the environment rather than conf.json because it is the one setting
// a deployment always has to state for itself, and a value merged out of a file
// that was written on a previous start is the kind of stale copy that sends the
// manager looking for servers that are not there.
func (config *Config) loadNodes() {
	raw := os.Getenv("SERVERS_JSON")
	if strings.TrimSpace(raw) == "" {
		log.Fatal("SERVERS_JSON is required: the manager is the only thing that knows the topology")
	}

	if err := json.Unmarshal([]byte(raw), &config.Nodes); err != nil {
		log.Fatalf("SERVERS_JSON is not valid JSON: %v", err)
	}
	if len(config.Nodes) == 0 {
		log.Fatal("SERVERS_JSON names no servers")
	}

	for _, node := range config.Nodes {
		if node.ID == "" {
			log.Fatalf("every server in SERVERS_JSON needs an id (got %+v)", node)
		}
		// An external instance is never contacted, so it has no API; it is addressed by the
		// ip:port a player dials instead.
		if node.External && node.Address == "" {
			log.Fatalf("external server %q needs an address", node.ID)
		}
		// A master tells the manager where each hosted instance's API is, so a seed with a
		// master does not have to repeat the ports. Without one, the address is required.
		if !node.External && node.API == "" && config.NodeMaster == "" {
			log.Fatalf("server %q needs an api address (or \"external\": true)", node.ID)
		}
	}

	if seconds, err := strconv.Atoi(os.Getenv("POLL_SECONDS")); err == nil && seconds > 0 {
		config.PollSeconds = seconds
	}

	log.Printf("managing %d servers, polling every %ds", len(config.Nodes), config.PollSeconds)
}

func (config Config) PollEvery() time.Duration {
	seconds := config.PollSeconds
	if seconds <= 0 {
		seconds = 5
	}
	return time.Duration(seconds) * time.Second
}

func (config *Config) updateConfigFile() {
	file, err := os.Open(config.ConfFile)
	if err != nil {
		// A missing conf.json is not fatal: the flags and the environment carry
		// everything the manager needs to start.
		log.Printf("no config file at %s, writing one: %v", config.ConfFile, err)
		config.writeConfigFile(Config{CookieEncryptionKey: "topsecretkey"})
		return
	}
	defer file.Close()

	var conf Config
	if err := json.NewDecoder(file).Decode(&conf); err != nil {
		log.Printf("config file %s is unreadable, writing a fresh one: %v", config.ConfFile, err)
		conf = Config{CookieEncryptionKey: "topsecretkey"}
	}

	resave := false

	// A cookie key that is missing or not valid base64 is generated rather than
	// left to panic the session store at the first login.
	if _, base64Err := base64.StdEncoding.DecodeString(conf.CookieEncryptionKey); conf.CookieEncryptionKey == "" || conf.CookieEncryptionKey == "topsecretkey" || base64Err != nil {
		log.Println("cookie encryption key missing or invalid, generating one")
		conf.CookieEncryptionKey = base64.StdEncoding.EncodeToString(securecookie.GenerateRandomKey(32))
		resave = true
	}

	if conf.DatabaseFile != "" {
		// Migrate the old leveldb database to sqlite, then forget the old name.
		conf.SQLiteDatabaseFile = filepath.Join(filepath.Dir(conf.DatabaseFile), "sqlite.db")
		MigrateLevelDBToSqlite(conf.DatabaseFile, conf.SQLiteDatabaseFile)
		conf.DatabaseFile = ""
		resave = true
	}

	if resave {
		config.writeConfigFile(conf)
	}
}

func (config *Config) writeConfigFile(conf Config) {
	file, err := os.Create(config.ConfFile)
	if err != nil {
		log.Fatalf("cannot write the config file: %v", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "\t")
	if err := encoder.Encode(conf); err != nil {
		log.Fatalf("cannot encode the config file: %v", err)
	}
}

// loadServerConfig merges conf.json over the flags.
//
// The file wins on purpose: it is rewritten from the environment on every start by
// the entrypoint, so the credentials a restart applies are the configured ones
// rather than whatever a previous run left behind.
func (config *Config) loadServerConfig() {
	config.updateConfigFile()

	file, err := os.Open(config.ConfFile)
	if err == nil {
		defer file.Close()

		decoder := json.NewDecoder(file)
		if err := decoder.Decode(&config); err != nil {
			log.Fatalf("cannot decode %s: %v", config.ConfFile, err)
		}
	}

	config.derivePaths()
}

// derivePaths puts everything the manager owns under its state directory, so
// nothing it writes can end up in the image or beside the interface's working
// directory.
func (config *Config) derivePaths() {
	if config.StateDir == "" {
		config.StateDir = "./fsm-data"
	}
	if config.ProfileRoot == "" {
		config.ProfileRoot = "/data/profile"
	}
	if err := os.MkdirAll(config.StateDir, 0o755); err != nil {
		log.Fatalf("cannot create %s: %v", config.StateDir, err)
	}

	if config.SQLiteDatabaseFile == "" {
		config.SQLiteDatabaseFile = filepath.Join(config.StateDir, "sqlite.db")
	}
	if config.CredentialsFile == "" {
		config.CredentialsFile = filepath.Join(config.StateDir, "factorio.auth")
	}
	if config.LogFile == "" {
		config.LogFile = filepath.Join(config.StateDir, "factorio-server-manager.log")
	}
	if config.MaxUploadSize == 0 {
		config.MaxUploadSize = 20 * 100000
	}
}

func (config *Config) mapFlags(flags Flags) {
	config.ConfFile = flags.ConfFile
	config.ServerIP = flags.ServerIP
	config.ServerPort = flags.ServerPort
	config.StateDir = flags.StateDir
	config.ProfileRoot = flags.ProfileRoot
	config.PollSeconds = flags.PollSeconds
	config.MaxUploadSize = flags.MaxUploadMB * 100000
}

// failOnError is for the settings the manager genuinely cannot run without.
func failOnError(err error, msg string) {
	if err != nil {
		log.Fatalf("%s: %s", msg, err)
		panic(fmt.Sprintf("%s: %s", msg, err))
	}
}
