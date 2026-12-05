package api

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// Where each server tells players to look for it.
//
// The address a node carries is the one the manager reaches it on, which is not always the
// one a *client* should dial: the same fleet answers on a LAN address and on a tailnet one,
// and a player's game can only be handed one of them. That choice therefore belongs to the
// owner, not to the stack's environment -- changing it here takes effect on the next push,
// with no redeploy and no restart.
func hostAddresses() map[string]string {
	raw, err := os.ReadFile(statePath("addresses.json"))
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		log.Printf("addresses: unreadable, ignoring: %v", err)
		return map[string]string{}
	}
	return out
}

func setHostAddress(id, address string) error {
	addresses := hostAddresses()
	if strings.TrimSpace(address) == "" {
		delete(addresses, id)
	} else {
		addresses[id] = strings.TrimSpace(address)
	}

	encoded, err := json.MarshalIndent(addresses, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath("addresses.json"), encoded, 0o644)
}

// dialAddress is what a player is told to dial: the owner's choice, or the address the node
// was configured with when nobody has chosen one.
func dialAddress(node nodes.Node) string {
	if address := hostAddresses()[node.ID]; address != "" {
		return address
	}
	return node.Address
}

// FleetAddressHandler sets the address one server hands to players.
func FleetAddressHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Address string `json:"address"`
	}
	if err := decodeBody(r, &body); err != nil {
		fail(w, http.StatusBadRequest, "%s", err)
		return
	}

	node, known := registry.Get(body.ID)
	if !known {
		fail(w, http.StatusNotFound, "no server called %q", body.ID)
		return
	}

	if err := setHostAddress(body.ID, body.Address); err != nil {
		fail(w, http.StatusInternalServerError, "%s", err)
		return
	}

	log.Printf("addresses: %s hands out %q", body.ID, dialAddress(node))

	// Sent out at once rather than on the next poll: the point of changing it is that the
	// fleet starts using it, and waiting for a signature to expire is waiting for nothing.
	safego.Go("a topology push", func() {
		topologyMu.Lock()
		topologySeen = map[string]string{}
		topologyMu.Unlock()
		pushTopology()
	})

	WriteResponse(w, map[string]any{"id": body.ID, "address": dialAddress(node)})
}

// FleetAddressesHandler answers what each server currently hands out.
func FleetAddressesHandler(w http.ResponseWriter, r *http.Request) {
	out := map[string]string{}
	for _, node := range registry.List() {
		out[node.ID] = dialAddress(node)
	}
	WriteResponse(w, out)
}
