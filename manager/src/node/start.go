package node

import (
	"fmt"
	"log"

	"github.com/OpenFactorioServerManager/factorio-server-manager/profile"
)

// Start brings the node up inside the manager process.
//
// With FLEET_ROOT or INSTANCES_JSON it is the master: the instance APIs and the master API
// are bound before this returns, so the manager's first poll has somewhere to go. Without
// them it is the single-instance node, for a host that still runs one server.
func Start() error {
	cfg := loadConfig()
	profile.SetRoot(cfg.ProfileRoot)
	if cfg.RCONPass == "" {
		return fmt.Errorf("RCON_PASS is required")
	}

	if cfg.FleetRoot != "" || cfg.InstancesJSON != "" {
		return NewMaster(cfg).Start()
	}

	go func() {
		if err := serveNode(cfg); err != nil {
			log.Fatalf("node: %v", err)
		}
	}()
	return nil
}
