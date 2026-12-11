package main

import (
	"fmt"
	"testing"

	"github.com/skycoin/skycoin-cx/t0-cx-core-valuetypes"
)

// chainRandomStateHashes are the hashes of the compiled image and the state
// after genesis of genetic.cx, as cx gave them before #822 made rand the
// random library. Chain mode seeds rand, so the gate must leave them alone.
var chainRandomStateHashes = "f4c6c4685b5ee470361f720ccd09f5d4c1509991987ffe5b319b0a455a263009 52992c36c85469f3a788cf65f15d6a4f3aa4289d25e372b95778026ae15ee285"

// TestFunctionalChainRandomStateHash fails when gating the random library
// changes the state of a chain that draws random numbers. A change of the
// language version changes the hashes too, and then they are updated here.
func TestFunctionalChainRandomStateHash(t *testing.T) {
	if valuetypes.PointerSizeBytes != 4 {
		t.Skip("the hashes are of the default 4 byte pointers")
	}
	step, _ := chainTestGenesis(t, chainSpecDefault(), "genetic.cx")
	if got := fmt.Sprintf("%x %x", step.StepPreviousHash, step.StepHash); got != chainRandomStateHashes {
		t.Errorf("genesis of genetic.cx hashes to %s, want %s", got, chainRandomStateHashes)
	}
}
