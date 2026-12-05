package safego

import (
	"sync"
	"testing"
)

func TestGoSurvivesAPanic(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	Go("a test panic", func() {
		defer wg.Done()
		panic("boom")
	})
	wg.Wait()
}

func TestDoSurvivesAPanicAndReturns(t *testing.T) {
	ran := false
	Do("a test panic", func() {
		panic("boom")
	})
	Do("a test no-op", func() {
		ran = true
	})
	if !ran {
		t.Fatal("Do did not return after a panic")
	}
}
