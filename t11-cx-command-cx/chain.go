package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/skycoin/skycoin-cx/t0-cx-core-valuetypes"
	"github.com/skycoin/skycoin-cx/t1-cx-core-opcodetable"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
	chain "github.com/skycoin/skycoin-cx/t5-cx-runtime-chain"
)

// chainCommand is the first argument of cx that runs a chain, see
// docs/Chain.md.
const chainCommand = "chain"

// chainStateOutputDefault is the state file cx chain genesis writes
// without -o.
const chainStateOutputDefault = "chain.cxstate"

// chainOptions holds the flags of cx chain. chainOptionsRest are the
// arguments that are not its flags: the sources of genesis, or the call
// arguments of apply after --call.
type chainOptions struct {
	chainOptionsSpec   string
	chainOptionsState  string
	chainOptionsOutput string
	chainOptionsCall   string
	chainOptionsHelp   bool
	chainOptionsRest   []string
}

// chainRun runs cx chain with args, the arguments after "chain", and
// returns the exit code.
func chainRun(args []string) int {
	if len(args) == 0 {
		chainUsagePrint()
		return valuetypes.CXCompilationError
	}
	options, problem := chainOptionsParse(args[1:])
	if options.chainOptionsHelp {
		chainUsagePrint()
		return valuetypes.CXSuccess
	}
	if problem != "" {
		return chainFail(problem)
	}
	switch args[0] {
	case "genesis":
		return chainGenesisRun(options)
	case "apply":
		return chainApplyRun(options)
	case "spec":
		if _, err := os.Stdout.Write(chain.SpecWrite(chainSpecDefault())); err != nil {
			return chainFail(err.Error())
		}
		return valuetypes.CXSuccess
	case "help", "-h", "--help":
		chainUsagePrint()
		return valuetypes.CXSuccess
	}
	return chainFail(fmt.Sprintf("unknown command %q, want genesis, apply or spec", args[0]))
}

// chainOptionsParse reads the flags of cx chain from args. Every argument
// after the value of --call is an argument of the call.
func chainOptionsParse(args []string) (options chainOptions, problem string) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if !strings.HasPrefix(arg, "-") {
			options.chainOptionsRest = append(options.chainOptionsRest, arg)
			continue
		}
		name, value, valueGiven := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		var target *string
		switch name {
		case "h", "help":
			options.chainOptionsHelp = true
			continue
		case "spec":
			target = &options.chainOptionsSpec
		case "state":
			target = &options.chainOptionsState
		case "o", "output":
			target = &options.chainOptionsOutput
		case "call":
			target = &options.chainOptionsCall
		default:
			options.chainOptionsRest = append(options.chainOptionsRest, arg)
			continue
		}
		if !valueGiven {
			if index+1 == len(args) {
				return options, fmt.Sprintf("flag %s needs a value", arg)
			}
			index++
			value = args[index]
		}
		*target = value
		if name == "call" {
			options.chainOptionsRest = append(options.chainOptionsRest, args[index+1:]...)
			break
		}
	}
	return options, ""
}

// chainSpecDefault is the spec cx chain spec prints: this language version
// and the memory sizes cx runs with by default.
func chainSpecDefault() chain.Spec {
	return chain.Spec{
		SpecLanguageVersion: opcodetable.LanguageVersionCurrent,
		SpecHeapInitial:     opcodetable.HeapSizeInit,
		SpecHeapMax:         opcodetable.MaxHeapSize,
		SpecStackSize:       opcodetable.StackSize,
	}
}

// chainSpecLoad reads the spec file options names and sets the memory sizes
// of the run from it.
func chainSpecLoad(options chainOptions) (chain.Spec, string) {
	if options.chainOptionsSpec == "" {
		return chain.Spec{}, "--spec is missing, cx chain spec prints one"
	}
	content, err := os.ReadFile(options.chainOptionsSpec)
	if err != nil {
		return chain.Spec{}, err.Error()
	}
	spec, problem := chain.SpecRead(content)
	if problem != nil {
		return spec, problem.RefusalMessage
	}
	chain.SpecMemoryApply(spec)
	return spec, ""
}

// chainGenesisRun compiles the sources, runs the program once and writes
// the first state.
func chainGenesisRun(options chainOptions) int {
	spec, problem := chainSpecLoad(options)
	if problem != "" {
		return chainFail(problem)
	}
	if len(options.chainOptionsRest) == 0 {
		return chainFail("genesis needs the source files of the program")
	}
	compileOptions, cxArgs, sourceCode, fileNames, start := runStart(options.chainOptionsRest)
	if !start {
		return valuetypes.CXSuccess
	}
	if len(cxArgs) > 0 {
		return chainFail("a chain program takes no program arguments")
	}
	if !parseProgram(compileOptions, fileNames, sourceCode) {
		return valuetypes.CXCompilationError
	}
	step, chainProblem := chain.StepGenesis(astbuild.AST, spec)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalMessage)
	}
	return chainStepWrite(options, chainStateOutputDefault, step)
}

// chainApplyRun loads the state, runs the call and writes the next state,
// over the state file without -o.
func chainApplyRun(options chainOptions) int {
	spec, problem := chainSpecLoad(options)
	if problem != "" {
		return chainFail(problem)
	}
	if options.chainOptionsState == "" || options.chainOptionsCall == "" {
		return chainFail("apply needs --state and --call")
	}
	state, err := os.ReadFile(options.chainOptionsState)
	if err != nil {
		return chainFail(err.Error())
	}
	if _, _, _, _, start := runStart(nil); !start {
		return valuetypes.CXSuccess
	}
	call := chain.Call{CallFunction: options.chainOptionsCall, CallArguments: options.chainOptionsRest}
	step, chainProblem := chain.StepApply(state, spec, call)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalMessage)
	}
	return chainStepWrite(options, options.chainOptionsState, step)
}

// chainStepWrite writes the state of step to -o, or to output without it,
// and prints its hash.
func chainStepWrite(options chainOptions, output string, step chain.Step) int {
	if options.chainOptionsOutput != "" {
		output = options.chainOptionsOutput
	}
	if err := os.WriteFile(output, step.StepState, 0o644); err != nil {
		return chainFail(err.Error())
	}
	fmt.Println(hex.EncodeToString(step.StepHash[:]))
	return valuetypes.CXSuccess
}

func chainFail(message string) int {
	fmt.Fprintf(os.Stderr, "cx chain: %s\n", message)
	return valuetypes.CXCompilationError
}

func chainUsagePrint() {
	fmt.Print(`Usage:
  cx chain spec
  cx chain genesis --spec file [-o state] source-files
  cx chain apply --spec file --state file [-o state] --call package.function [arguments]

Runs a CX program as the state of a chain, see docs/Chain.md.

spec      Prints a chain spec with this language version and the default
          memory sizes.
genesis   Compiles the program, runs *init and main once and writes the
          state, chain.cxstate without -o. Prints the state hash.
apply     Loads the state, calls a function already in it with the
          arguments, and writes the next state over --state without -o.
          Prints the state hash. No code is added to the state.

The state hash is the sha256 of the state file, the canonical image of the
program and its memory.
`)
}
