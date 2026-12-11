package main

import (
	"testing"

	"github.com/skycoin/skycoin-cx/t3-cx-core-ast"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
	printer "github.com/skycoin/skycoin-cx/t4-cx-runtime-printer"

	chain "github.com/skycoin/cx-chain/cx-chain.state"
)

// compileTimeIfSource keeps one branch of each #if. The branches not taken
// call functions that do not exist, which is no error since they are not
// compiled.
const compileTimeIfSource = `package main

const Mode i32 = 2

#if Mode == 2 {
func value() (out i32) {
	out = 22
}
} #else {
func value() (out i32) {
	out = missing()
}
}

func main() {
	#if Mode > 1 && cx.Version > 2600000000 {
		i32.print(value())
	} #else if cx.LibraryEnabled("net") {
		net.Nothing()
	} #else {
		alsoMissing()
	}
}
`

// compileTimeIfSourcePlain is compileTimeIfSource with the taken branches
// written plainly, on the same lines.
const compileTimeIfSourcePlain = `package main

const Mode i32 = 2


func value() (out i32) {
	out = 22
}






func main() {

		i32.print(value())





}
`

// compileTimeIfChainCompile compiles source as main.cx as cx-chain compiles
// a program and returns the compile errors.
func compileTimeIfChainCompile(t *testing.T, source string) []string {
	t.Helper()
	initProgram()
	astbuild.AST.CxIrState.CxIrStateCompileTarget.CompileTargetChain = true
	astbuild.TemporaryVariableCounter = 0
	var problems []string
	if err := chainSourcesCompile([]ast.CXSourceFilePathText{"main.cx"}, []string{source}); err != nil {
		_, texts := printer.CompileErrorsCollect(astbuild.AST)
		for _, text := range texts {
			problems = append(problems, string(text))
		}
		if len(problems) == 0 {
			problems = append(problems, err.Error())
		}
	}
	astbuild.AST.CxIrState.CxIrStateMngGrowBoundary()
	astbuild.AST.CxIrState.StringPool.StringPoolFreeze()
	return problems
}

// TestFunctionalCompileTimeIfChainGenesis runs genesis of the program with #if and of
// the plain one in chain mode and wants the same hashes.
func TestFunctionalCompileTimeIfChainGenesis(t *testing.T) {
	spec := chainSpecDefault()
	var steps [2]chain.Step
	for index, source := range []string{compileTimeIfSource, compileTimeIfSourcePlain} {
		chain.SpecMemoryApply(spec)
		if problems := compileTimeIfChainCompile(t, source); problems != nil {
			t.Fatalf("compile errors: %q", problems)
		}
		var problem *chain.Refusal
		printed := captureStdout(t, func() { steps[index], problem = chain.StepGenesis(astbuild.AST, spec) })
		if problem != nil {
			t.Fatalf("genesis: %s", problem.RefusalDescriptionText)
		}
		if printed != "22\n" {
			t.Fatalf("genesis printed %q, want %q", printed, "22\n")
		}
	}
	if steps[0].StepPreviousHash != steps[1].StepPreviousHash || steps[0].StepHash != steps[1].StepHash {
		t.Fatalf("hashes with #if %x %x, plain %x %x", steps[0].StepPreviousHash, steps[0].StepHash, steps[1].StepPreviousHash, steps[1].StepHash)
	}
}
