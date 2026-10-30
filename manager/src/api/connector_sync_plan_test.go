package api

import "testing"

func groups(incoming, outgoing, buffer platformRequestList) *syncGroupsReply {
	return &syncGroupsReply{OK: true, Exists: true, Hub: true, Incoming: incoming, Outgoing: outgoing, Buffer: buffer}
}

func req(item string, count int64) platformRequest {
	return platformRequest{Item: item, Quality: "normal", Count: count}
}

func list(entries ...platformRequest) platformRequestList {
	return platformRequestList(entries)
}

func readFor(planet string, planetGroups, spaceGroups *syncGroupsReply, incoming, outgoing platformRequestList) syncRead {
	return syncRead{
		Planet: planet, PlanetGroups: planetGroups, SpaceGroups: spaceGroups,
		Incoming: incoming, Outgoing: outgoing,
	}
}

func TestPlanSyncOwnership(t *testing.T) {
	read := readFor("nauvis",
		groups(list(req("iron", 5)), nil, nil),
		groups(nil, list(req("copper", 3)), nil),
		list(req("iron", 5)), list(req("copper", 3)))
	actions, _ := planSync([]syncRead{read}, nil)
	if len(actions) != 2 {
		t.Fatalf("want 2 actions, got %d", len(actions))
	}
	var planet, space *syncAction
	for i := range actions {
		if actions[i].Server == "nauvis" {
			planet = &actions[i]
		}
		if actions[i].Server == "space" {
			space = &actions[i]
		}
	}
	if planet == nil || planet.Groups["outgoing"] == nil {
		t.Fatal("the space-owned outgoing was not sent to the planet")
	}
	if space == nil || space.Groups["incoming"] == nil {
		t.Fatal("the planet-owned incoming was not sent to space")
	}
	if planet.Groups["incoming"] != nil || space.Groups["outgoing"] != nil {
		t.Fatal("a side wrote the list it does not own")
	}
}

func TestPlanSyncBufferConflict(t *testing.T) {
	read := readFor("nauvis",
		groups(nil, nil, list(req("a", 1))),
		groups(nil, nil, list(req("b", 1))),
		nil, nil)
	actions, conflicts := planSync([]syncRead{read}, nil)
	if len(conflicts) != 1 {
		t.Fatalf("want one conflict, got %v", conflicts)
	}
	if len(actions) != 1 || actions[0].Server != "nauvis" {
		t.Fatalf("only the planet copy should be corrected: %#v", actions)
	}
	buffer, ok := actions[0].Groups["buffer"].([]platformRequest)
	if !ok || len(buffer) != 1 || buffer[0].Item != "b" {
		t.Fatalf("space buffer did not win: %#v", actions[0].Groups["buffer"])
	}
}

func TestPlanSyncEmptyVsAbsent(t *testing.T) {
	read := readFor("nauvis",
		groups(nil, nil, nil),
		groups(list(req("x", 1)), nil, nil),
		nil, nil)
	actions, _ := planSync([]syncRead{read}, map[string]bool{"nauvis": true})
	if len(actions) != 1 || actions[0].Server != "space" {
		t.Fatalf("want one space action, got %#v", actions)
	}
	incoming, ok := actions[0].Groups["incoming"].([]platformRequest)
	if !ok || incoming == nil || len(incoming) != 0 {
		t.Fatalf("an empty truth must be sent as an empty list, got %#v", actions[0].Groups["incoming"])
	}
}

func TestPlanSyncFailedReadSkipsWrites(t *testing.T) {
	read := readFor("nauvis", nil, nil, nil, nil)
	read.Failed = true
	actions, _ := planSync([]syncRead{read}, nil)
	if len(actions) != 0 {
		t.Fatalf("a failed read must not write: %#v", actions)
	}
}

func TestPlanSyncMigrationOnce(t *testing.T) {
	read := readFor("nauvis",
		groups(list(req("a", 10)), nil, nil),
		groups(nil, nil, nil),
		list(req("a", 4)), nil)
	read.PlanetCargo = &syncCargoReply{Cargo: platformItemList{}}
	read.SpaceCargo = &syncCargoReply{Cargo: platformItemList{}}
	read.PlanetLayout = &syncLayoutReply{Layout: ""}
	read.SpaceLayout = &syncLayoutReply{Layout: ""}

	actions, _ := planSync([]syncRead{read}, nil)
	if len(actions) != 2 {
		t.Fatalf("want 2 migration actions, got %d", len(actions))
	}
	for _, action := range actions {
		buffer, ok := action.Groups["buffer"].([]platformRequest)
		if !ok || len(buffer) != 1 || buffer[0].Count != 6 {
			t.Fatalf("excess was not migrated: %#v", action.Groups["buffer"])
		}
		if action.Groups["mark_buffer_migrated"] != true {
			t.Fatal("migration did not mark the planet")
		}
	}

	migrated := map[string]bool{"nauvis": true}
	actions, _ = planSync([]syncRead{read}, migrated)
	for _, action := range actions {
		if action.Groups["mark_buffer_migrated"] == true {
			t.Fatal("migration ran twice")
		}
	}
}

func TestPlanSyncNoPlanetRequestCountsForEveryPlanet(t *testing.T) {
	// The mod's derived list already expanded this to every planet (import_from nil/all).
	reads := []syncRead{}
	for _, planet := range []string{"nauvis", "vulcanus", "fulgora"} {
		reads = append(reads, readFor(planet,
			groups(nil, nil, nil),
			groups(nil, nil, nil),
			nil, list(req("repair-pack", 50))))
	}
	actions, _ := planSync(reads, nil)
	if len(actions) != 3 {
		t.Fatalf("want 3 planet actions, got %d", len(actions))
	}
	for _, action := range actions {
		outgoing, ok := action.Groups["outgoing"].([]platformRequest)
		if !ok || len(outgoing) != 1 || outgoing[0].Count != 50 {
			t.Fatalf("planet %s did not get 50 repair packs: %#v", action.Planet, action.Groups["outgoing"])
		}
	}

	// import_from = nauvis: only nauvis has the derived 50.
	narrow := []syncRead{
		readFor("nauvis", groups(nil, nil, nil), groups(nil, nil, nil), nil, list(req("repair-pack", 50))),
		readFor("vulcanus", groups(nil, nil, nil), groups(nil, nil, nil), nil, nil),
		readFor("fulgora", groups(nil, nil, nil), groups(nil, nil, nil), nil, nil),
	}
	actions, _ = planSync(narrow, nil)
	if len(actions) != 1 || actions[0].Planet != "nauvis" {
		t.Fatalf("only nauvis should be written: %#v", actions)
	}
}
