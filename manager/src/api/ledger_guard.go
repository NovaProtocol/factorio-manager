package api

import (
	"fmt"
	"log"

	"github.com/OpenFactorioServerManager/factorio-server-manager/nodes"
)

// The guard every path goes through before it writes a hub.
//
// The ledger is the authority for connector item counts once it exists. A hub that reports
// something else is not a second opinion to merge: it is corrected to the ledger, or -- when
// the difference is the size of a runaway -- the instance is stopped so the fleet cannot
// spread it. One function decides, so the start apply, the probe reconcile and the startup
// sync cannot disagree with each other.
//
// Two rules that came out of losing real items to this:
//
//   - A row that was never recorded is not a value. Writing "the ledger says this hub should
//     hold 0" for an item the ledger has never seen is how a full hub was emptied, so a
//     missing row skips the item entirely.
//   - The request count is a limit, not a target. Being over it is normal in flight; being
//     multiples over it is a symptom of exactly this bug, so only that shuts anything down.
const (
	// ledgerRunawayFactor is how far over its request count a hub has to be before the
	// ledger treats it as a bug rather than as cargo in flight.
	ledgerRunawayFactor = 3.0
)

// ledgerItemSide names one connector side the way the log reads it.
func ledgerItemSide(planet, side string) string {
	name := sideName(planet)
	if side == "space" {
		return name + " space side connector"
	}
	return name + " planet side connector"
}

// sideName is the human name of a planet, for the log: "Nauvis", not "nauvis".
func sideName(planet string) string {
	if planet == "" {
		return "Unknown"
	}
	runes := []rune(planet)
	if runes[0] >= 'a' && runes[0] <= 'z' {
		runes[0] -= 'a' - 'A'
	}
	return string(runes)
}

// ledgerGuardItem is what one path wants to do with one item on one hub.
type ledgerGuardVerdict struct {
	// Correct is the count the hub should hold, and whether anything should be written.
	Correct bool
	Count   int64
	// Shutdown says the difference is a runaway: stop the instance instead of writing.
	Shutdown bool
	// Reason is the line that was logged, for a caller that wants to report it.
	Reason string
}

// judgeLedgerItem compares one hub's reading against the ledger and decides what to do.
//
// `known` is the ledger's count and `recorded` says the ledger actually holds that row: an
// item the ledger has never recorded has no authority to enforce, so it is left alone.
func judgeLedgerItem(planet, side, item, quality string, reported, known int64, recorded bool) ledgerGuardVerdict {
	// An incomplete or impossible reading is not a reading. A hub cannot hold minus ten
	// spidertrons, and a guard that answered it would write that to a hub named "".
	if planet == "" || item == "" || reported < 0 || known < 0 {
		return ledgerGuardVerdict{}
	}

	where := fmt.Sprintf("%s %s/%s", ledgerItemSide(planet, side), item, ledgerQuality(quality))

	if !recorded {
		// Never written: the hub is the only thing that knows, and writing 0 would empty it.
		return ledgerGuardVerdict{}
	}

	if reported == known {
		return ledgerGuardVerdict{}
	}

	// A zero on the ledger side is not an instruction to empty a hub.
	//
	// A pod delta can drive a row to 0 while the hub still holds the items -- measured on the
	// live fleet, `agricultural-science-pack` at 0 in the ledger against 2,000 in the hub. A
	// sync whose whole purpose is to keep the two sides equal must never resolve that by
	// deleting the inventory: the row is what is wrong, so it is reported and left for a
	// rebuild instead of being enforced.
	if known == 0 && reported > 0 {
		msg := fmt.Sprintf("%s reported %s, ledger stores 0. Action: not writing it; the ledger row looks lost, rebuild the ledger",
			where, commaInt(reported))
		ledgerLogf("WARNING: %s.", msg)
		return ledgerGuardVerdict{Reason: msg}
	}

	// Over the limit by a runaway multiple: that is this bug, not cargo. The limit is the
	// request when there is one and the ledger's own count otherwise -- the request is the
	// number the hub was asked to hold, so a hub 3x past it is not carrying cargo.
	// The limit is the request when the ledger has one. With no request there is nothing to
	// be a multiple of, and the ledger's own count is a poor proxy: a row of 100 against a
	// hub's 100,000 would read as a runaway for an item nobody ever requested. So a missing
	// request means a correction, never a shutdown.
	limit := known
	if request, ok := ledgerItemRequest(planet, side, item, quality); ok && request > 0 {
		limit = request
	} else {
		limit = 0
	}
	if limit > 0 {
		ratio := float64(reported) / float64(limit)
		if ratio >= ledgerRunawayFactor && reported > limit {
			msg := fmt.Sprintf("%s reported %s. %s over the request count (%.2fx). Action: temporary shutdown for possible bug",
				where, commaInt(reported), commaInt(reported-limit), ratio)
			ledgerLogf("WARNING: %s.", msg)
			return ledgerGuardVerdict{Shutdown: true, Reason: msg}
		}
	}

	msg := fmt.Sprintf("%s reported %s, ledger stores %s. Action: set count to %s",
		where, commaInt(reported), commaInt(known), commaInt(known))
	ledgerLogf("WARNING: %s.", msg)
	return ledgerGuardVerdict{Correct: true, Count: known, Reason: msg}
}

// commaInt renders 110342 as 110,342, so a log line is readable at a glance.
func commaInt(value int64) string {
	digits := fmt.Sprintf("%d", value)
	sign := ""
	if value < 0 {
		sign, digits = "-", digits[1:]
	}
	out := ""
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out += ","
		}
		out += string(d)
	}
	return sign + out
}

// ledgerShutdownInstance stops one instance because the ledger found a runaway.
//
// It is a kill, not a save: the whole point is to stop the fault from being written back over
// the world. The fleet's own watchdog is what notices and restarts, and the ledger log is what
// tells the operator why it happened.
func ledgerShutdownInstance(planet, reason string) {
	if registry == nil {
		return
	}
	node, known := registry.Get(planet)
	if !known {
		return
	}
	ledgerLogf("SHUTDOWN: %s. Action: instance stopped, no save written", reason)
	log.Printf("ledger: stopping %s: %s", planet, reason)
	if err := registry.Post(node, "/kill", map[string]string{}, nil, nodes.WriteTimeout); err != nil {
		ledgerLogf("ERROR: could not stop %s: %v", planet, err)
	}
}
