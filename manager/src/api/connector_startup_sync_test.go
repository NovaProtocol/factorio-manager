package api

import "testing"

func TestSameItemsAggregatesRepeatedStacks(t *testing.T) {
	left := platformItemList{
		{Item: "calcite", Quality: "normal", Count: 50},
		{Item: "calcite", Quality: "normal", Count: 50},
		{Item: "iron-plate", Quality: "normal", Count: 10},
	}
	right := platformItemList{
		{Item: "calcite", Quality: "normal", Count: 100},
		{Item: "iron-plate", Quality: "normal", Count: 10},
	}
	if !sameItems(left, right) {
		t.Fatal("repeated stacks were not summed")
	}
	right[0].Count = 99
	if sameItems(left, right) {
		t.Fatal("a real cargo difference was ignored")
	}
}

func TestMigrationSkipsLiveRequest(t *testing.T) {
	read := readFor("nauvis",
		groups(list(req("fusion-power-cell", 50)), nil, nil),
		groups(nil, nil, nil),
		list(req("fusion-power-cell", 500)), nil)
	read.PlanetCargo = &syncCargoReply{Cargo: platformItemList{}}
	read.SpaceCargo = &syncCargoReply{Cargo: platformItemList{}}
	read.PlanetLayout = &syncLayoutReply{Layout: ""}
	read.SpaceLayout = &syncLayoutReply{Layout: ""}

	actions, _ := planSync([]syncRead{read}, nil)
	for _, action := range actions {
		if buffer, ok := action.Groups["buffer"].([]platformRequest); ok && len(buffer) > 0 {
			t.Fatalf("a live incoming item was migrated into buffer: %#v", buffer)
		}
	}
}
