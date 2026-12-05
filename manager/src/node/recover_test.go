package node

import (
	"sync"
	"testing"
	"time"

	"github.com/OpenFactorioServerManager/factorio-server-manager/safego"
)

// These tests would take the whole test binary down if the containment were missing: a
// panic in a goroutine is not recovered by the test runner.

func TestSafeDoContainsAPanic(t *testing.T) {
	returned := false

	safego.Do("the test", func() { panic("boom") })

	returned = true
	if !returned {
		t.Fatal("safeDo did not return")
	}
}

func TestSafeGoContainsAPanic(t *testing.T) {
	var done sync.WaitGroup
	done.Add(1)

	safego.Go("the test", func() {
		defer done.Done()
		panic("boom")
	})

	finished := make(chan struct{})
	go func() {
		done.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the goroutine did not finish")
	}
}

func TestRunContainedTurnsAPanicIntoAnError(t *testing.T) {
	_, err := runContained(func() (any, error) { panic("boom") })
	if err == nil {
		t.Fatal("a panicking job returned no error")
	}
}
