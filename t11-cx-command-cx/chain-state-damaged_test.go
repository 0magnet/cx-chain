package cx

import (
	"math/rand/v2"
	"testing"

	chain "github.com/skycoin/skycoin-cx/t5-cx-runtime-chain"
)

// chainStateDamage is one byte of a damaged state, the offset and its value.
type chainStateDamage struct {
	offset int
	value  byte
}

// chainStateDamages crashed cx chain apply with a Go panic or an assert on
// the counter state before the loader checked the references of a state.
var chainStateDamages = [][]chainStateDamage{
	{{806, 101}},
	{{622, 37}, {810, 63}},
	{{644, 67}, {3400, 171}, {809, 103}},
	{{959, 156}},
	{{1645, 19}},
	{{966, 7}},
	{{774, 78}, {962, 138}},
	{{2767, 105}, {997, 189}, {77, 80}},
	{{859, 41}, {77, 67}},
	{{963, 183}},
	{{481, 179}, {127, 119}},
	{{1136, 105}, {549, 44}, {810, 32}},
	{{962, 215}, {2405, 42}, {1935, 215}},
}

// TestFunctionalChainStateDamaged applies a call to damaged counter states, the
// damages above and random ones of a fixed seed. Each apply returns a
// step or a refusal, and none ends the process.
func TestFunctionalChainStateDamaged(t *testing.T) {
	spec := chainSpecDefault()
	genesis, _ := chainTestGenesis(t, spec, "counter.cx")
	call, problem := chain.CallParse("bc.incCounter")
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	damages := chainStateDamages
	random := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		damage := make([]chainStateDamage, 1+random.IntN(4))
		for i := range damage {
			damage[i] = chainStateDamage{random.IntN(len(genesis.StepState)), byte(random.IntN(256))}
		}
		damages = append(damages, damage)
	}
	refused := 0
	for _, damage := range damages {
		state := append([]byte(nil), genesis.StepState...)
		for _, d := range damage {
			if d.offset < len(state) {
				state[d.offset] = d.value
			}
		}
		captureStdout(t, func() { _, problem = chain.StepApply(state, spec, call) })
		if problem != nil {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("no damaged state was refused")
	}
}
