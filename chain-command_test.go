package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/skycoin/skycoin/src/cipher"

	"github.com/skycoin/skycoin-cx/t0-cx-library-driver/t0-cx-runtime-hostpath"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"

	chain "github.com/skycoin/cx-chain/cx-chain.state"
)

// chainTestExamples is the directory of the chain examples.
const chainTestExamples = "cx-chain.examples"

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
	// A compile in a fresh process numbers its temporaries from 0, as here.
	astbuild.TemporaryVariableCounter = 0
	compileRunSources(t, []string{name}, []string{string(source)})
	var step chain.Step
	var problem *chain.Refusal
	printed := captureStdout(t, func() { step, problem = chain.StepGenesis(astbuild.AST, spec) })
	if problem != nil {
		t.Fatalf("genesis of %s: %s", name, problem.RefusalDescriptionText)
	}
	return step, printed
}

// chainTestApply runs the call text on state and returns the step and what
// it printed.
func chainTestApply(t *testing.T, spec chain.Spec, state []byte, text string) (chain.Step, string) {
	t.Helper()
	call, problem := chain.CallParse(chain.CallLineText(text))
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	var step chain.Step
	printed := captureStdout(t, func() { step, problem = chain.StepApply(state, spec, call) })
	if problem != nil {
		t.Fatalf("call %s: %s", text, problem.RefusalDescriptionText)
	}
	return step, printed
}

// TestFunctionalChainCounter runs the counter through genesis and three calls. Each
// call starts from the hash the one before ended with, and a run of the
// same steps gives the same hashes.
func TestFunctionalChainCounter(t *testing.T) {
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

// TestFunctionalChainSlicesAndStrings keeps slice and str globals on the heap across
// calls, the state that the 2019 and 2020 chains lost, and a call that only
// reads leaves the state as it was.
func TestFunctionalChainSlicesAndStrings(t *testing.T) {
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

// TestFunctionalChainContract appends to a []str global set by a literal, which
// crashed the 2019 peer and failed the second call on cx-chains.
func TestFunctionalChainContract(t *testing.T) {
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

// TestFunctionalChainApplyRefused refuses a call that names no function in the
// state, gives the wrong arguments, or a state with other memory sizes.
func TestFunctionalChainApplyRefused(t *testing.T) {
	spec := chainSpecDefault()
	step, _ := chainTestGenesis(t, spec, "counter.cx")
	for _, text := range []string{"bc.missing", "missing.incCounter", "bc.addCounter", "bc.addCounter x", "bc.addCounter 1 2", "incCounter"} {
		call, problem := chain.CallParse(chain.CallLineText(text))
		if problem == nil {
			_, problem = chain.StepApply(step.StepState, spec, call)
		}
		if problem == nil {
			t.Errorf("call %q was not refused", text)
		}
	}
	other := spec
	other.SpecStackSizeBytes *= 2
	if _, problem := chain.StepApply(step.StepState, other, chain.Call{CallFunction: "bc.incCounter"}); problem == nil || !strings.Contains(string(problem.RefusalDescriptionText), "stack") {
		t.Errorf("a spec with another stack size was not refused: %v", problem)
	}
	chain.SpecMemoryApply(spec)
}

// TestFunctionalChainSpecRoundTrip reads back the spec it writes, with and without a
// list of calls, and refuses another language version.
func TestFunctionalChainSpecRoundTrip(t *testing.T) {
	spec := chainSpecDefault()
	listed := chainSpecDefault()
	listed.SpecCalls = []chain.SpecCallPatternText{"bank.deposit", "token.*"}
	for _, want := range []chain.Spec{spec, listed} {
		read, problem := chain.SpecRead(chain.SpecWrite(want))
		if problem != nil || !reflect.DeepEqual(read, want) {
			t.Fatalf("read back %+v, %v, want %+v", read, problem, want)
		}
	}
	spec.SpecLanguageVersion--
	if _, problem := chain.SpecRead(chain.SpecWrite(spec)); problem == nil {
		t.Fatal("another language version was not refused")
	}
}

// TestFunctionalChainCallText reads back the call line it writes.
func TestFunctionalChainCallText(t *testing.T) {
	call := chain.Call{CallFunction: "bc.add", CallArguments: []chain.CallArgumentText{"6", "Wonder land", `a "quote"`, ""}}
	read, problem := chain.CallParse(chain.CallText(call))
	if problem != nil || read.CallFunction != call.CallFunction || !slices.Equal(read.CallArguments, call.CallArguments) {
		t.Fatalf("read back %+v, %v, want %+v", read, problem, call)
	}
}

// TestFunctionalChainGeneticSeeded runs genetic, whose rand calls draw from the
// source seeded with the hash of the state before each step. Two replays of
// the same calls give the same output and hashes, which the old chains did
// not. A fresh compile in this process names its temporaries apart, so the
// replays share one genesis, and cx-chain replay checks genesis.
func TestFunctionalChainGeneticSeeded(t *testing.T) {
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

// TestFunctionalChainModeRefused refuses at genesis a program that calls a library,
// reads the clock or calls a float function that depends on the host, in
// specs of version 1 and 2.
func TestFunctionalChainModeRefused(t *testing.T) {
	spec := chainSpecDefault()
	specVersion1 := spec
	specVersion1.SpecVersion = chain.SpecVersionFloatHostDependentRefused
	for _, source := range []string{
		"package main\nimport \"sys/time\"\nfunc main() {\n\tvar t i64\n\tt = time.UnixNano()\n\ti64.print(t)\n}\n",
		"package main\nfunc main() {\n\tvar x f64\n\tx = f64.sin(1.0D)\n\tf64.print(x)\n}\n",
		"package main\nimport \"sys/cipher\"\nfunc main() {\n\tvar pubKey []ui8\n\tvar secKey []ui8\n\tpubKey, secKey = cipher.KeyPairGenerate()\n\ti32.print(len(pubKey) + len(secKey))\n}\n",
		"package main\nimport \"sys/os\"\nfunc main() {\n\tos.TerminalClear()\n\ti32.print(os.TerminalKeyRead())\n}\n",
		"package main\nimport \"sys/cxshell\"\nfunc main() {\n\tvar code i32\n\tvar out str\n\tvar errText str\n\tcode, out, errText = cxshell.Run(\"echo hi\")\n\ti32.print(code + len(out) + len(errText))\n}\n",
	} {
		for _, spec := range []chain.Spec{specVersion1, spec} {
			initProgram()
			chain.SpecMemoryApply(spec)
			compileRunSources(t, []string{"refused.cx"}, []string{source})
			_, problem := chain.StepGenesis(astbuild.AST, spec)
			if problem == nil || problem.RefusalCode != chain.RefusalCodeOperation {
				t.Errorf("genesis of %q with spec version %d was not refused: %v", source, spec.SpecVersion, problem)
			}
		}
	}
}

// chainTestCompile compiles the chain example name with the memory sizes of
// spec, as a node does before genesis or a replay.
func chainTestCompile(t *testing.T, spec chain.Spec, name string) {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(chainTestExamples, name))
	if err != nil {
		t.Fatal(err)
	}
	initProgram()
	chain.SpecMemoryApply(spec)
	astbuild.TemporaryVariableCounter = 0
	compileRunSources(t, []string{name}, []string{string(source)})
}

// chainTestCalls reads the calls file of the chain example name.
func chainTestCalls(t *testing.T, name string) []chain.Call {
	t.Helper()
	callsFile, err := hostpath.ChainFileNew(filepath.Join(chainTestExamples, strings.TrimSuffix(name, ".cx")+".calls"))
	if err != nil {
		t.Fatal(err)
	}
	calls, problem := chainCallsRead(callsFile)
	if problem != "" {
		t.Fatal(problem)
	}
	return calls
}

// TestFunctionalChainTwoNodes publishes each example on node A and replays the log
// it writes on node B, which compiles the program itself and must reach
// the hash of every entry. make test-wasm runs node B as cx-chain.wasm too.
func TestFunctionalChainTwoNodes(t *testing.T) {
	spec := chainSpecDefault()
	publicKey, secretKey := cipher.GenerateKeyPair()
	for _, name := range []string{"counter.cx", "genetic.cx", "slices.cx", "contract.cx"} {
		chainTestCompile(t, spec, name)
		var published []chain.Step
		var entries []chain.LogEntry
		var problem *chain.Refusal
		printedA := captureStdout(t, func() {
			published, entries, problem = chain.LogPublish(astbuild.AST, spec, chainTestCalls(t, name), secretKey)
		})
		if problem != nil {
			t.Fatalf("%s: publish: %s", name, problem.RefusalDescriptionText)
		}
		received, problem := chain.LogRead(chain.LogWrite(entries))
		if problem != nil {
			t.Fatalf("%s: %s", name, problem.RefusalDescriptionText)
		}
		chainTestCompile(t, spec, name)
		var replayed []chain.Step
		printedB := captureStdout(t, func() { replayed, problem = chain.LogReplay(astbuild.AST, spec, received, publicKey) })
		if problem != nil {
			t.Fatalf("%s: replay: %s", name, problem.RefusalDescriptionText)
		}
		if len(replayed) != len(published) || printedA != printedB {
			t.Fatalf("%s: %d steps printing %q, the replay %d printing %q", name, len(published), printedA, len(replayed), printedB)
		}
		for index := range published {
			if replayed[index].StepHash != published[index].StepHash {
				t.Fatalf("%s: step %d is %x on node A and %x on node B", name, index, published[index].StepHash, replayed[index].StepHash)
			}
			t.Logf("%s: %d %x", name, index, replayed[index].StepHash)
		}
	}
}

// TestFunctionalChainTamperedRefused changes the call or a hash of one entry of a
// counter log. Node B refuses the entry whether the change keeps the old
// signature or is signed again by the publisher, whose state hashes the
// replay then contradicts, and refuses a log signed by another key.
func TestFunctionalChainTamperedRefused(t *testing.T) {
	spec := chainSpecDefault()
	publicKey, secretKey := cipher.GenerateKeyPair()
	chainTestCompile(t, spec, "counter.cx")
	var entries []chain.LogEntry
	var problem *chain.Refusal
	captureStdout(t, func() {
		_, entries, problem = chain.LogPublish(astbuild.AST, spec, chainTestCalls(t, "counter.cx"), secretKey)
	})
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	tampers := []struct {
		name   string
		change func(entry *chain.LogEntry)
	}{
		{"call", func(entry *chain.LogEntry) { entry.LogEntryCall = `bc.addCounter "11"` }},
		{"state hash", func(entry *chain.LogEntry) { entry.LogEntryStateHash[0] ^= 1 }},
		{"previous hash", func(entry *chain.LogEntry) { entry.LogEntryPreviousHash[0] ^= 1 }},
		{"sequence", func(entry *chain.LogEntry) { entry.LogEntrySequence++ }},
		{"step count", func(entry *chain.LogEntry) { entry.LogEntryStepCount++ }},
	}
	for _, tamper := range tampers {
		for _, signAgain := range []bool{false, true} {
			tampered := append([]chain.LogEntry(nil), entries...)
			tamper.change(&tampered[3])
			if signAgain {
				signature, err := cipher.SignHash(chain.LogEntryHash(tampered[3]), secretKey)
				if err != nil {
					t.Fatal(err)
				}
				tampered[3].LogEntrySignature = signature
			}
			chainTestCompile(t, spec, "counter.cx")
			var replayed []chain.Step
			captureStdout(t, func() { replayed, problem = chain.LogReplay(astbuild.AST, spec, tampered, publicKey) })
			if problem == nil || problem.RefusalCode != chain.RefusalCodeEntry || len(replayed) != 3 {
				t.Errorf("%s changed, signed again %v: %d steps, %v, want entry 3 refused", tamper.name, signAgain, len(replayed), problem)
				continue
			}
			t.Logf("%s changed, signed again %v: %s", tamper.name, signAgain, problem.RefusalDescriptionText)
		}
	}
	otherPublicKey, _ := cipher.GenerateKeyPair()
	chainTestCompile(t, spec, "counter.cx")
	captureStdout(t, func() { _, problem = chain.LogReplay(astbuild.AST, spec, entries, otherPublicKey) })
	if problem == nil {
		t.Error("a log replayed with another public key was not refused")
	}
}

// chainTestApplyRefusal runs the call text on state and returns its
// refusal, failing when there is none.
func chainTestApplyRefusal(t *testing.T, spec chain.Spec, state []byte, text string) *chain.Refusal {
	t.Helper()
	call, problem := chain.CallParse(chain.CallLineText(text))
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	captureStdout(t, func() { _, problem = chain.StepApply(state, spec, call) })
	if problem == nil {
		t.Fatalf("call %s was not refused", text)
	}
	return problem
}

// TestFunctionalChainStepLimit stops a call that never ends at the step limit with
// the state unchanged, and the next call works. A call that takes exactly
// the limit passes, and one step less refuses it.
func TestFunctionalChainStepLimit(t *testing.T) {
	spec := chainSpecDefault()
	step, _ := chainTestGenesis(t, spec, "loop.cx")
	before := append([]byte(nil), step.StepState...)
	problem := chainTestApplyRefusal(t, spec, step.StepState, "bc.spin")
	if problem.RefusalCode != chain.RefusalCodeStepLimit {
		t.Fatalf("bc.spin: %d %s, want the step limit", problem.RefusalCode, problem.RefusalDescriptionText)
	}
	if !bytes.Equal(before, step.StepState) {
		t.Fatal("the refused call changed the state")
	}
	next, printed := chainTestApply(t, spec, step.StepState, "bc.count 3")
	if printed != "counter 3\n" || next.StepStepCount != 20 {
		t.Fatalf("bc.count 3 after the refused call printed %q in %d steps", printed, next.StepStepCount)
	}
	exact := spec
	exact.SpecStepLimit = 5*100 + 5
	if counted, _ := chainTestApply(t, exact, step.StepState, "bc.count 100"); counted.StepStepCount != exact.SpecStepLimit {
		t.Fatalf("bc.count 100 took %d steps, want %d", counted.StepStepCount, exact.SpecStepLimit)
	}
	exact.SpecStepLimit--
	if problem := chainTestApplyRefusal(t, exact, step.StepState, "bc.count 100"); problem.RefusalCode != chain.RefusalCodeStepLimit {
		t.Fatalf("bc.count 100 one step over: %s", problem.RefusalDescriptionText)
	}
}

// TestFunctionalChainStepLimitGenesis stops a genesis that never ends.
func TestFunctionalChainStepLimitGenesis(t *testing.T) {
	spec := chainSpecDefault()
	spec.SpecStepLimit = 1000
	initProgram()
	chain.SpecMemoryApply(spec)
	compileRunSources(t, []string{"spin.cx"}, []string{"package main\nfunc main() {\n\tfor true {\n\t}\n}\n"})
	var problem *chain.Refusal
	captureStdout(t, func() { _, problem = chain.StepGenesis(astbuild.AST, spec) })
	if problem == nil || problem.RefusalCode != chain.RefusalCodeStepLimit {
		t.Fatalf("genesis that never ends: %v", problem)
	}
}

// chainTestStepCounts are the steps of genesis and the calls of each
// example, the same on every host. Only genesis of genetic.cx is here, as its
// calls draw from rand seeded with the state hash, which a compile in this
// process changes (TestFunctionalChainGeneticSeeded). check-chain-386.sh and
// check-chain-wasm.sh compare every count of cx-chain with cx-chain-386 and cx-chain.wasm.
var chainTestStepCounts = map[string][]uint64{
	"counter.cx":  {0, 2, 2, 2, 2},
	"genetic.cx":  {1239},
	"slices.cx":   {71, 2, 2, 82},
	"contract.cx": {22, 1, 1, 29},
}

// TestFunctionalChainStepCounts publishes each example and checks its step counts.
func TestFunctionalChainStepCounts(t *testing.T) {
	spec := chainSpecDefault()
	_, secretKey := cipher.GenerateKeyPair()
	for name, want := range chainTestStepCounts {
		chainTestCompile(t, spec, name)
		var steps []chain.Step
		var problem *chain.Refusal
		captureStdout(t, func() { steps, _, problem = chain.LogPublish(astbuild.AST, spec, chainTestCalls(t, name), secretKey) })
		if problem != nil {
			t.Fatalf("%s: %s", name, problem.RefusalDescriptionText)
		}
		got := make([]uint64, min(len(steps), len(want)))
		for index := range got {
			got[index] = steps[index].StepStepCount
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s took %v steps, want %v", name, got, want)
		}
	}
}

// TestFunctionalChainRecursionRefused refuses at genesis a program with a cycle of
// calls, direct or mutual, and names the cycle.
func TestFunctionalChainRecursionRefused(t *testing.T) {
	spec := chainSpecDefault()
	for _, test := range []struct {
		source string
		cycle  string
	}{
		{"package main\nfunc down(n i32) {\n\tif n > 0 {\n\t\tdown(n - 1)\n\t}\n}\nfunc main() {\n\tdown(3)\n}\n", "main.down -> main.down"},
		{"package bc\nfunc even(n i32) (r bool) {\n\tr = true\n\tif n > 0 {\n\t\tr = odd(n - 1)\n\t}\n}\nfunc odd(n i32) (r bool) {\n\tif n > 0 {\n\t\tr = third(n - 1)\n\t}\n}\nfunc third(n i32) (r bool) {\n\tr = even(n)\n}\npackage main\nfunc main() {\n}\n", "bc."},
	} {
		initProgram()
		chain.SpecMemoryApply(spec)
		compileRunSources(t, []string{"recursive.cx"}, []string{test.source})
		var problem *chain.Refusal
		captureStdout(t, func() { _, problem = chain.StepGenesis(astbuild.AST, spec) })
		if problem == nil || problem.RefusalCode != chain.RefusalCodeRecursion || !strings.Contains(string(problem.RefusalDescriptionText), test.cycle) {
			t.Errorf("genesis of %q: %v, want a recursion refusal naming %s", test.source, problem, test.cycle)
			continue
		}
		t.Log(problem.RefusalDescriptionText)
	}
}

// TestFunctionalChainLogFormatOld refuses a log of format 1, written before step
// counts, with a message that says so.
func TestFunctionalChainLogFormatOld(t *testing.T) {
	old := "# CX chain log, see docs/Chain.md\n[entries] sequence previous-hash state-hash signature call\n"
	if _, problem := chain.LogRead([]byte(old)); problem == nil || !strings.Contains(string(problem.RefusalDescriptionText), "format 1") {
		t.Fatalf("a log of format 1: %v", problem)
	}
}

// TestFunctionalChainFloatRefused refuses at genesis every use of f32 and f64 in a spec
// of version 2 (decision D194), and runs the same programs in a spec of
// version 1, which refused only the float functions that depend on the host.
func TestFunctionalChainFloatRefused(t *testing.T) {
	spec := chainSpecDefault()
	specVersion1 := spec
	specVersion1.SpecVersion = chain.SpecVersionFloatHostDependentRefused
	for _, test := range []struct {
		source string
		where  string
	}{
		{"package main\nfunc main() {\n\ti32.print(f32.i32(2.5))\n}\n", "main.main"},
		{"package main\nfunc main() {\n\tvar x f64\n\ti32.print(3)\n}\n", "main.main"},
		{"package main\nfunc main() {\n\tvar n i32 = 7\n\tvar x f32\n\tx = i32.f32(n)\n\tf32.print(x)\n}\n", "main.main"},
		{"package main\nfunc main() {\n\tvar x f32\n\tx = f32.sqrt(4.0)\n\tf32.print(x)\n}\n", "main.main"},
		{"package main\nfunc main() {\n\ti64.print(f64.i64(f64.max(1.0D, 2.0D)))\n}\n", "main.main"},
		{"package main\nfunc main() {\n\tvar s []f32\n\ts = append(s, 1.0)\n\ti32.print(len(s))\n}\n", "main.main"},
		{"package bc\nfunc half(n i32) (h f32) {\n\th = i32.f32(n) / 2.0\n}\npackage main\nfunc main() {\n}\n", "bc.half"},
		{"package bc\nvar rate f64\npackage main\nfunc main() {\n}\n", "the global bc.rate"},
		{"package bc\nconst Rate f64 = 2\npackage main\nfunc main() {\n}\n", "the const bc.Rate"},
		{"package bc\nconst (\n\tHalf = 0.5\n\tQuarter\n)\npackage main\nfunc main() {\n}\n", "the const bc.Half"},
		{"package bc\ntype Point struct {\n\tx f32\n\ty i32\n}\npackage main\nfunc main() {\n}\n", "the struct bc.Point"},
		{"package bc\ntype Point struct {\n\tx f32\n}\nvar p Point\nfunc read() (n i32) { global p\n\tn = f32.i32(p.x)\n}\npackage main\nfunc main() {\n}\n", "bc."},
	} {
		initProgram()
		chain.SpecMemoryApply(spec)
		compileRunSources(t, []string{"float.cx"}, []string{test.source})
		var problem *chain.Refusal
		captureStdout(t, func() { _, problem = chain.StepGenesis(astbuild.AST, spec) })
		if problem == nil || problem.RefusalCode != chain.RefusalCodeOperation || !strings.Contains(string(problem.RefusalDescriptionText), "f32 or f64") || !strings.Contains(string(problem.RefusalDescriptionText), test.where) {
			t.Errorf("genesis of %q: %v, want a float refusal naming %s", test.source, problem, test.where)
			continue
		}
		initProgram()
		chain.SpecMemoryApply(specVersion1)
		compileRunSources(t, []string{"float.cx"}, []string{test.source})
		captureStdout(t, func() { _, problem = chain.StepGenesis(astbuild.AST, specVersion1) })
		if problem != nil {
			t.Errorf("genesis of %q with spec version 1: %s", test.source, problem.RefusalDescriptionText)
		}
	}
}

// chainTestSpecVersion1 is a spec, a program with floats, its calls, the log
// and public key that cx-chain publish wrote before spec version 2.
const chainTestSpecVersion1 = "testdata/chain-spec-version-1"

// TestFunctionalChainSpecVersion1LogReplay replays the log of a spec of version 1 and
// must reach every hash and step count it holds. The state holds the language
// version, so the log is republished after a change of the language version.
func TestFunctionalChainSpecVersion1LogReplay(t *testing.T) {
	specText, err := os.ReadFile(filepath.Join(chainTestSpecVersion1, "spec.txt"))
	if err != nil {
		t.Fatal(err)
	}
	spec, problem := chain.SpecRead(specText)
	if spec.SpecVersion != chain.SpecVersionFloatHostDependentRefused || !bytes.Equal(chain.SpecWrite(spec), specText) {
		t.Fatalf("the spec reads as version %d and writes back as\n%s", spec.SpecVersion, chain.SpecWrite(spec))
	}
	if problem != nil {
		t.Skipf("%s, republish %s with cx-chain publish", problem.RefusalDescriptionText, chainTestSpecVersion1)
	}
	publicKeyText, err := os.ReadFile(filepath.Join(chainTestSpecVersion1, "public_key.txt"))
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := cipher.PubKeyFromHex(strings.TrimSpace(string(publicKeyText)))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(chainTestSpecVersion1, "genetic-float.cxlog"))
	if err != nil {
		t.Fatal(err)
	}
	entries, problem := chain.LogRead(content)
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	source, err := os.ReadFile(filepath.Join(chainTestSpecVersion1, "genetic-float.cx"))
	if err != nil {
		t.Fatal(err)
	}
	initProgram()
	chain.SpecMemoryApply(spec)
	astbuild.TemporaryVariableCounter = 0
	compileRunSources(t, []string{"genetic-float.cx"}, []string{string(source)})
	var steps []chain.Step
	captureStdout(t, func() { steps, problem = chain.LogReplay(astbuild.AST, spec, entries, publicKey) })
	if problem != nil {
		t.Fatalf("replay: %s", problem.RefusalDescriptionText)
	}
	if len(steps) != len(entries) {
		t.Fatalf("replayed %d steps of %d entries", len(steps), len(entries))
	}
}

// chainTestConstants is a chain program whose state uses integer and string
// consts (skycoin-cx#683).
const chainTestConstants = `package bc

const (
	StateIdle i32 = iota
	StateBusy
	StateDone
)

const Step ui64 = 1 << 3
const Label = "state"

var state i32
var total ui64

func advance() {
	global state, total
	state = state + 1
	if state > StateDone {
		state = StateIdle
	}
	total = total + Step
	printf("%s %d %d\n", Label, state, total)
}

package cx

func main() {
}
`

// TestFunctionalChainConstants runs a program with consts through genesis and two
// calls, twice, and gets the same hashes, as consts are no floats.
func TestFunctionalChainConstants(t *testing.T) {
	spec := chainSpecDefault()
	var first [3][32]byte
	for run := 0; run < 2; run++ {
		initProgram()
		chain.SpecMemoryApply(spec)
		astbuild.TemporaryVariableCounter = 0
		compileRunSources(t, []string{"constants.cx"}, []string{chainTestConstants})
		var step chain.Step
		var problem *chain.Refusal
		captureStdout(t, func() { step, problem = chain.StepGenesis(astbuild.AST, spec) })
		if problem != nil {
			t.Fatalf("genesis: %s", problem.RefusalDescriptionText)
		}
		hashes := [3][32]byte{step.StepHash}
		for count, want := range []string{"state 1 8\n", "state 2 16\n"} {
			var printed string
			step, printed = chainTestApply(t, spec, step.StepState, "bc.advance")
			if printed != want {
				t.Fatalf("call %d printed %q, want %q", count+1, printed, want)
			}
			hashes[count+1] = step.StepHash
		}
		if run == 0 {
			first = hashes
		} else if hashes != first {
			t.Fatalf("hashes %x, then %x", first, hashes)
		}
	}
}
