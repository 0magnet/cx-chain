package cx

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/skycoin/skycoin/src/cipher"

	"github.com/skycoin/skycoin-cx/t0-cx-library-driver/t0-cx-runtime-hostpath"
	"github.com/skycoin/skycoin-cx/t3-cx-core-ast"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
	chain "github.com/skycoin/skycoin-cx/t5-cx-runtime-chain"
	"github.com/skycoin/skycoin-cx/t7-cx-runtime-libraries"
)

// chainTestBank is the chain example of three packages, main, ledger and
// token, each in a directory of its own.
var chainTestBank = []string{"main.cx", "ledger/ledger.cx", "token/token.cx"}

// chainTestBankCopy copies the files of the bank example below dir and
// returns their paths in the order of order.
func chainTestBankCopy(t *testing.T, dir string, order []int) []hostpath.SourceFile {
	t.Helper()
	var paths []hostpath.SourceFile
	for _, index := range order {
		source, err := os.ReadFile(filepath.Join(chainTestExamples, "bank", chainTestBank[index]))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "bank", filepath.FromSlash(chainTestBank[index]))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, source, 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, chainTestSourceFile(t, path))
	}
	return paths
}

// chainTestCompilePaths compiles the source files at paths in chain mode,
// named and ordered as chainCompile names and orders them.
func chainTestCompilePaths(t *testing.T, spec chain.Spec, paths []hostpath.SourceFile) error {
	t.Helper()
	canonical, err := chain.SourcesCanonical(paths)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]ast.CXSourceFilePathText, len(canonical))
	sources := make([]string, len(canonical))
	for index, source := range canonical {
		content, err := os.ReadFile(source.SourcePath.Text())
		if err != nil {
			t.Fatal(err)
		}
		names[index], sources[index] = source.SourceName, string(content)
	}
	initProgram()
	chain.SpecMemoryApply(spec)
	astbuild.TemporaryVariableCounter = 0
	astbuild.AST = libraries.ProgramMake()
	libraries.PackagesRegister(astbuild.AST)
	astbuild.AST.CxIrState.CxIrStateCompileTarget.CompileTargetChain = true
	if err := compileSourceStrings(names, sources); err != nil {
		return err
	}
	astbuild.AST.CxIrState.CxIrStateMngGrowBoundary()
	astbuild.AST.CxIrState.StringPool.StringPoolFreeze()
	return nil
}

// chainTestBankPublish compiles the bank example from paths and publishes
// its calls, returning the steps, the entries and what the calls printed.
func chainTestBankPublish(t *testing.T, spec chain.Spec, paths []hostpath.SourceFile, secretKey cipher.SecKey) ([]chain.Step, []chain.LogEntry, string) {
	t.Helper()
	if err := chainTestCompilePaths(t, spec, paths); err != nil {
		t.Fatal(err)
	}
	var steps []chain.Step
	var entries []chain.LogEntry
	var problem *chain.Refusal
	printed := captureStdout(t, func() {
		steps, entries, problem = chain.LogPublish(astbuild.AST, spec, chainTestCalls(t, "bank.cx"), secretKey)
	})
	if problem != nil {
		t.Fatalf("publish: %s", problem.RefusalDescriptionText)
	}
	return steps, entries, printed
}

// TestFunctionalChainSourcesCanonical names the files of one directory by their base
// names, as before, and the files of a tree by their paths in it.
func TestFunctionalChainSourcesCanonical(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		paths []string
		want  []ast.CXSourceFilePathText
	}{
		{[]string{"a/b/counter.cx"}, []ast.CXSourceFilePathText{"counter.cx"}},
		{[]string{"a/z.cx", "a/m.cx"}, []ast.CXSourceFilePathText{"m.cx", "z.cx"}},
		{[]string{"a/token/token.cx", "a/main.cx", "a/ledger/ledger.cx"}, []ast.CXSourceFilePathText{"ledger/ledger.cx", "main.cx", "token/token.cx"}},
		{[]string{"a/x/one.cx", "a/y/one.cx"}, []ast.CXSourceFilePathText{"x/one.cx", "y/one.cx"}},
	}
	for _, test := range cases {
		var paths []hostpath.SourceFile
		for _, path := range test.paths {
			paths = append(paths, chainTestSourceFile(t, filepath.Join(root, filepath.FromSlash(path))))
		}
		canonical, err := chain.SourcesCanonical(paths)
		if err != nil {
			t.Fatal(err)
		}
		var names []ast.CXSourceFilePathText
		for _, source := range canonical {
			names = append(names, source.SourceName)
			if source.SourcePath != paths[source.SourceIndex] {
				t.Errorf("%s has index %d of %v", source.SourcePath.Text(), source.SourceIndex, paths)
			}
		}
		if !slices.Equal(names, test.want) {
			t.Errorf("%v named %v, want %v", test.paths, names, test.want)
		}
	}
	if _, err := chain.SourcesCanonical([]hostpath.SourceFile{chainTestSourceFile(t, filepath.Join(root, "a.cx")), chainTestSourceFile(t, filepath.Join(root, "a.cx"))}); err == nil {
		t.Error("a file given twice was not refused")
	}
}

// TestFunctionalChainPackages publishes the bank example, whose state is the globals
// of three packages and whose calls go to each of them, and replays it from
// a copy at another path with the files given in another order.
func TestFunctionalChainPackages(t *testing.T) {
	spec := chainSpecDefault()
	publicKey, secretKey := cipher.GenerateKeyPair()
	published, entries, printed := chainTestBankPublish(t, spec, chainTestBankCopy(t, t.TempDir(), []int{0, 1, 2}), secretKey)
	for _, want := range []string{"refused 500 from bob to carol\n", "status 2, supply 156, mints 2\nalice 70\nbob 80\ncarol 5\npool 6\nmoves 1\n"} {
		if !strings.Contains(printed, want) {
			t.Errorf("the calls printed %q, want %q in it", printed, want)
		}
	}
	other := filepath.Join(t.TempDir(), "deeper", "still")
	if err := chainTestCompilePaths(t, spec, chainTestBankCopy(t, other, []int{2, 0, 1})); err != nil {
		t.Fatal(err)
	}
	var replayed []chain.Step
	var problem *chain.Refusal
	captureStdout(t, func() { replayed, problem = chain.LogReplay(astbuild.AST, spec, entries, publicKey) })
	if problem != nil {
		t.Fatalf("replay: %s", problem.RefusalDescriptionText)
	}
	for index := range published {
		if replayed[index].StepHash != published[index].StepHash {
			t.Fatalf("step %d is %x published and %x replayed", index, published[index].StepHash, replayed[index].StepHash)
		}
	}
	state, err := ast.Deserialize(replayed[len(replayed)-1].StepState, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ast.ProgramMemoryRelease(state)
	var packages []string
	for index := range state.CXPackages {
		packages = append(packages, string(state.CXProgramNameText(state.CXPackages[index].NameGid)))
	}
	ledgerAt, mainAt, tokenAt := slices.Index(packages, "ledger"), slices.Index(packages, "main"), slices.Index(packages, "token")
	if ledgerAt < 0 || ledgerAt > mainAt || mainAt > tokenAt {
		t.Errorf("the packages of the state are %v, want ledger, main and token in that order", packages)
	}
}

// TestFunctionalChainPackagesTamperedRefused changes the call of one entry of the
// bank log, to another package and to other arguments, and the replay
// refuses that entry.
func TestFunctionalChainPackagesTamperedRefused(t *testing.T) {
	spec := chainSpecDefault()
	publicKey, secretKey := cipher.GenerateKeyPair()
	paths := chainTestBankCopy(t, t.TempDir(), []int{0, 1, 2})
	_, entries, _ := chainTestBankPublish(t, spec, paths, secretKey)
	if entries[4].LogEntryCall != `ledger.credit "carol" "5"` {
		t.Fatalf("entry 4 is %q", entries[4].LogEntryCall)
	}
	for _, call := range []chain.CallLineText{`ledger.credit "carol" "6"`, `token.mint "carol" "5"`, `main.status`} {
		tampered := slices.Clone(entries)
		tampered[4].LogEntryCall = call
		signature, err := cipher.SignHash(chain.LogEntryHash(tampered[4]), secretKey)
		if err != nil {
			t.Fatal(err)
		}
		tampered[4].LogEntrySignature = signature
		if err := chainTestCompilePaths(t, spec, paths); err != nil {
			t.Fatal(err)
		}
		var replayed []chain.Step
		var problem *chain.Refusal
		captureStdout(t, func() { replayed, problem = chain.LogReplay(astbuild.AST, spec, tampered, publicKey) })
		if problem == nil || problem.RefusalCode != chain.RefusalCodeEntry || len(replayed) != 4 {
			t.Errorf("entry 4 changed to %s: %d steps, %v, want entry 4 refused", call, len(replayed), problem)
		}
	}
}

// TestFunctionalChainCallsListed refuses a call to a function the [calls] section
// of the spec does not list, and runs the ones it lists, by name or by
// package.*. A call without a package is a call of main.
func TestFunctionalChainCallsListed(t *testing.T) {
	spec := chainSpecDefault()
	spec.SpecCalls = []chain.SpecCallPatternText{"token.*", "main.status"}
	paths := chainTestBankCopy(t, t.TempDir(), []int{0, 1, 2})
	if err := chainTestCompilePaths(t, spec, paths); err != nil {
		t.Fatal(err)
	}
	var step chain.Step
	var problem *chain.Refusal
	captureStdout(t, func() { step, problem = chain.StepGenesis(astbuild.AST, spec) })
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	for _, text := range []string{"ledger.credit carol 5", "ledger.show", "main.main", "main"} {
		if problem := chainTestApplyRefusal(t, spec, step.StepState, text); problem.RefusalCode != chain.RefusalCodeCallNotListed {
			t.Errorf("call %s: %v, want RefusalCodeCallNotListed", text, problem)
		}
	}
	step, _ = chainTestApply(t, spec, step.StepState, "token.mint carol 5")
	_, printed := chainTestApply(t, spec, step.StepState, "status")
	if !strings.Contains(printed, "carol 5\n") {
		t.Errorf("status printed %q", printed)
	}
	for _, bad := range []string{"status", "bank.", ".status", "a b"} {
		listed := chainSpecDefault()
		listed.SpecCalls = []chain.SpecCallPatternText{chain.SpecCallPatternText(bad)}
		if _, problem := chain.SpecRead(chain.SpecWrite(listed)); problem == nil {
			t.Errorf("a [calls] entry %q was not refused", bad)
		}
	}
}

// TestFunctionalChainPackagesStepLimit counts the steps a call takes in the functions
// of other packages it calls. token.airdrop calls ledger.credit once per
// round, so each round costs more steps than ledger.credit, and the call
// reaches the step limit of a spec with one step too few.
func TestFunctionalChainPackagesStepLimit(t *testing.T) {
	spec := chainSpecDefault()
	if err := chainTestCompilePaths(t, spec, chainTestBankCopy(t, t.TempDir(), []int{0, 1, 2})); err != nil {
		t.Fatal(err)
	}
	var genesis chain.Step
	var problem *chain.Refusal
	captureStdout(t, func() { genesis, problem = chain.StepGenesis(astbuild.AST, spec) })
	if problem != nil {
		t.Fatal(problem.RefusalDescriptionText)
	}
	credit, _ := chainTestApply(t, spec, genesis.StepState, "ledger.credit pool 2")
	two, _ := chainTestApply(t, spec, genesis.StepState, "token.airdrop 2 2")
	three, _ := chainTestApply(t, spec, genesis.StepState, "token.airdrop 3 2")
	if round := three.StepStepCount - two.StepStepCount; round <= credit.StepStepCount {
		t.Fatalf("a round of token.airdrop takes %d steps, ledger.credit alone %d", round, credit.StepStepCount)
	}
	exact := spec
	exact.SpecStepLimit = three.StepStepCount
	if counted, _ := chainTestApply(t, exact, genesis.StepState, "token.airdrop 3 2"); counted.StepHash != three.StepHash {
		t.Fatal("token.airdrop 3 2 at its exact step limit gave another state")
	}
	exact.SpecStepLimit--
	if problem := chainTestApplyRefusal(t, exact, genesis.StepState, "token.airdrop 3 2"); problem.RefusalCode != chain.RefusalCodeStepLimit {
		t.Fatalf("token.airdrop 3 2 one step over the limit: %v", problem)
	}
}

// TestFunctionalChainImportFromSourcesOnly refuses a chain program that imports a
// package whose files it does not give, which a run outside a chain would
// look for under CXPATH of the host.
func TestFunctionalChainImportFromSourcesOnly(t *testing.T) {
	paths := chainTestBankCopy(t, t.TempDir(), []int{0, 2})
	var err error
	captureStdout(t, func() { err = chainTestCompilePaths(t, chainSpecDefault(), paths) })
	if err == nil {
		t.Fatal("main and token compiled without the files of ledger")
	}
}

// chainTestSourceFile is pathText as a host source file path.
func chainTestSourceFile(t *testing.T, pathText string) hostpath.SourceFile {
	t.Helper()
	sourceFile, err := hostpath.SourceFileNew(pathText)
	if err != nil {
		t.Fatal(err)
	}
	return sourceFile
}
