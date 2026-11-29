package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
	chain "github.com/skycoin/skycoin-cx/t5-cx-runtime-chain"
)

// chainTestExamples is the directory of the chain examples.
const chainTestExamples = "../tests/examples/chain"

// chainTestGenesis compiles the chain example name with the memory sizes of
// spec and runs its genesis, returning the step and what it printed.
func chainTestGenesis(t *testing.T, spec chain.Spec, name string) (chain.Step, string) {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(chainTestExamples, name))
	if err != nil {
		t.Fatal(err)
	}
	initProgram()
	chain.SpecMemoryApply(spec)
	compileRunSources(t, []string{name}, []string{string(source)})
	var step chain.Step
	var problem *chain.Refusal
	printed := captureStdout(t, func() { step, problem = chain.StepGenesis(astbuild.AST, spec) })
	if problem != nil {
		t.Fatalf("genesis of %s: %s", name, problem.RefusalMessage)
	}
	return step, printed
}

// chainTestApply runs the call text on state and returns the step and what
// it printed.
func chainTestApply(t *testing.T, spec chain.Spec, state []byte, text string) (chain.Step, string) {
	t.Helper()
	call, problem := chain.CallParse(text)
	if problem != nil {
		t.Fatal(problem.RefusalMessage)
	}
	var step chain.Step
	printed := captureStdout(t, func() { step, problem = chain.StepApply(state, spec, call) })
	if problem != nil {
		t.Fatalf("call %s: %s", text, problem.RefusalMessage)
	}
	return step, printed
}

// TestChainCounter runs the counter through genesis and three calls. Each
// call starts from the hash the one before ended with, and a run of the
// same steps gives the same hashes.
func TestChainCounter(t *testing.T) {
	spec := chainSpecDefault()
	var first []chain.Step
	for run := 0; run < 2; run++ {
		step, _ := chainTestGenesis(t, spec, "counter.cx")
		steps := []chain.Step{step}
		for count := 1; count <= 3; count++ {
			next, printed := chainTestApply(t, spec, step.StepState, "bc.incCounter")
			if want := "Blockchain counter: " + string(rune('0'+count)) + "\n"; printed != want {
				t.Fatalf("call %d printed %q, want %q", count, printed, want)
			}
			if next.StepPreviousHash != step.StepHash {
				t.Fatalf("call %d starts from %x, the state before is %x", count, next.StepPreviousHash, step.StepHash)
			}
			step = next
			steps = append(steps, step)
		}
		if run == 0 {
			first = steps
			continue
		}
		for index := range steps {
			if steps[index].StepHash != first[index].StepHash {
				t.Fatalf("step %d: hash %x, then %x", index, first[index].StepHash, steps[index].StepHash)
			}
		}
	}
}

// TestChainSlicesAndStrings keeps slice and str globals on the heap across
// calls, the state that the 2019 and 2020 chains lost, and a call that only
// reads leaves the state as it was.
func TestChainSlicesAndStrings(t *testing.T) {
	spec := chainSpecDefault()
	step, printed := chainTestGenesis(t, spec, "slices.cx")
	if printed != "1\n2\n3\n4\nOnce\nupon\na\ntime\n" {
		t.Fatalf("genesis printed %q", printed)
	}
	step, _ = chainTestApply(t, spec, step.StepState, "bc.add 5 in")
	step, _ = chainTestApply(t, spec, step.StepState, `bc.add 6 "Wonder land"`)
	shown, printed := chainTestApply(t, spec, step.StepState, "bc.show")
	if want := "1\n2\n3\n4\n5\n6\nOnce\nupon\na\ntime\nin\nWonder land\n"; printed != want {
		t.Fatalf("bc.show printed %q, want %q", printed, want)
	}
	if shown.StepHash != step.StepHash {
		t.Fatalf("bc.show changed the state from %x to %x", step.StepHash, shown.StepHash)
	}
}

// TestChainContract appends to a []str global set by a literal, which
// crashed the 2019 peer and failed the second call on cx-chains.
func TestChainContract(t *testing.T) {
	spec := chainSpecDefault()
	step, _ := chainTestGenesis(t, spec, "contract.cx")
	for _, address := range []string{"first", "second", "third"} {
		step, _ = chainTestApply(t, spec, step.StepState, "bc.addAddress "+address)
	}
	_, printed := chainTestApply(t, spec, step.StepState, "bc.showAddresses")
	if want := "UEUEUE\nueououeuoeu\nfirst\nsecond\nthird\n"; printed != want {
		t.Fatalf("bc.showAddresses printed %q, want %q", printed, want)
	}
}

// TestChainApplyRefused refuses a call that names no function in the
// state, gives the wrong arguments, or a state with other memory sizes.
func TestChainApplyRefused(t *testing.T) {
	spec := chainSpecDefault()
	step, _ := chainTestGenesis(t, spec, "counter.cx")
	for _, text := range []string{"bc.missing", "missing.incCounter", "bc.addCounter", "bc.addCounter x", "bc.addCounter 1 2", "incCounter"} {
		call, problem := chain.CallParse(text)
		if problem == nil {
			_, problem = chain.StepApply(step.StepState, spec, call)
		}
		if problem == nil {
			t.Errorf("call %q was not refused", text)
		}
	}
	other := spec
	other.SpecStackSize *= 2
	if _, problem := chain.StepApply(step.StepState, other, chain.Call{CallFunction: "bc.incCounter"}); problem == nil || !strings.Contains(problem.RefusalMessage, "stack") {
		t.Errorf("a spec with another stack size was not refused: %v", problem)
	}
	chain.SpecMemoryApply(spec)
}

// TestChainSpecRoundTrip reads back the spec it writes and refuses another
// language version.
func TestChainSpecRoundTrip(t *testing.T) {
	spec := chainSpecDefault()
	read, problem := chain.SpecRead(chain.SpecWrite(spec))
	if problem != nil || read != spec {
		t.Fatalf("read back %+v, %v, want %+v", read, problem, spec)
	}
	spec.SpecLanguageVersion--
	if _, problem := chain.SpecRead(chain.SpecWrite(spec)); problem == nil {
		t.Fatal("another language version was not refused")
	}
}

// TestChainCallText reads back the call line it writes.
func TestChainCallText(t *testing.T) {
	call := chain.Call{CallFunction: "bc.add", CallArguments: []string{"6", "Wonder land", `a "quote"`, ""}}
	read, problem := chain.CallParse(chain.CallText(call))
	if problem != nil || read.CallFunction != call.CallFunction || strings.Join(read.CallArguments, "|") != strings.Join(call.CallArguments, "|") {
		t.Fatalf("read back %+v, %v, want %+v", read, problem, call)
	}
}

// TestChainGeneticSeeded runs genetic, whose rand calls draw from the
// source seeded with the hash of the state before each step. Two replays of
// the same calls give the same output and hashes, which the old chains did
// not. A fresh compile in this process names its temporaries apart, so the
// replays share one genesis, and cx chain replay checks genesis.
func TestChainGeneticSeeded(t *testing.T) {
	spec := chainSpecDefault()
	genesis, _ := chainTestGenesis(t, spec, "genetic.cx")
	var hashes []string
	var outputs []string
	for run := 0; run < 2; run++ {
		next, printed := chainTestApply(t, spec, genesis.StepState, "bc.reproduce 10")
		again, printedAgain := chainTestApply(t, spec, next.StepState, "bc.reproduce 10")
		if !strings.Contains(printedAgain, "Iteration 11,") {
			t.Fatalf("the second call printed %q, want it to go on from iteration 11", printedAgain)
		}
		hashes = append(hashes, fmt.Sprintf("%x %x", next.StepHash, again.StepHash))
		outputs = append(outputs, printed+printedAgain)
	}
	if hashes[0] != hashes[1] || outputs[0] != outputs[1] {
		t.Fatalf("two replays differ:\n%s\n%s\n%s\n%s", hashes[0], hashes[1], outputs[0], outputs[1])
	}
}

// TestChainModeRefused refuses at genesis a program that calls a library,
// reads the clock or calls a float function that depends on the host.
func TestChainModeRefused(t *testing.T) {
	spec := chainSpecDefault()
	for _, source := range []string{
		"package main\nimport \"sys/time\"\nfunc main() {\n\tvar t i64\n\tt = time.UnixNano()\n\ti64.print(t)\n}\n",
		"package main\nfunc main() {\n\tvar x f64\n\tx = f64.sin(1.0D)\n\tf64.print(x)\n}\n",
		"package main\nimport \"sys/cipher\"\nfunc main() {\n\tvar pubKey []ui8\n\tvar secKey []ui8\n\tpubKey, secKey = cipher.KeyPairGenerate()\n\ti32.print(len(pubKey) + len(secKey))\n}\n",
	} {
		initProgram()
		chain.SpecMemoryApply(spec)
		compileRunSources(t, []string{"refused.cx"}, []string{source})
		_, problem := chain.StepGenesis(astbuild.AST, spec)
		if problem == nil || problem.RefusalCode != chain.RefusalCodeOperation {
			t.Errorf("genesis of %q was not refused: %v", source, problem)
		}
	}
}
