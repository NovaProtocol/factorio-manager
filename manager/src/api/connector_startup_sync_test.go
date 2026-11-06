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
