package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/skycoin/skycoin/src/cipher"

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

// chainLogOutputDefault is the log cx chain publish writes without -o.
const chainLogOutputDefault = "chain.cxlog"

// chainExitRefused is the exit code of cx chain replay when it refuses an
// entry of the log.
const chainExitRefused = 64

// chainOptions holds the flags of cx chain. chainOptionsRest are the
// arguments that are not its flags: the sources of genesis, or the call
// arguments of apply after --call.
type chainOptions struct {
	chainOptionsSpec          string
	chainOptionsState         string
	chainOptionsOutput        string
	chainOptionsCall          string
	chainOptionsCalls         string
	chainOptionsLog           string
	chainOptionsPublicKey     string
	chainOptionsSecretKey     string
	chainOptionsFiber         string
	chainOptionsDirectory     string
	chainOptionsPort          string
	chainOptionsHTTP          string
	chainOptionsPeer          string
	chainOptionsNode          string
	chainOptionsBlockInterval string
	chainOptionsCount         string
	chainOptionsWait          bool
	chainOptionsHelp          bool
	chainOptionsRest          []string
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
	case "publish":
		return chainPublishRun(options)
	case "replay":
		return chainReplayRun(options)
	case "key":
		return chainKeyRun()
	case "spec":
		if _, err := os.Stdout.Write(chain.SpecWrite(chainSpecDefault())); err != nil {
			return chainFail(err.Error())
		}
		return valuetypes.CXSuccess
	case "fiber", "node", "call", "split", "state":
		return chainNodeCommandRun(args[0], options)
	case "help", "-h", "--help":
		chainUsagePrint()
		return valuetypes.CXSuccess
	}
	return chainFail(fmt.Sprintf("unknown command %q, want genesis, apply, key, publish, replay, spec, fiber, node, call, split or state", args[0]))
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
		case "wait":
			options.chainOptionsWait = true
			continue
		case "fiber":
			target = &options.chainOptionsFiber
		case "data-dir":
			target = &options.chainOptionsDirectory
		case "port":
			target = &options.chainOptionsPort
		case "http":
			target = &options.chainOptionsHTTP
		case "peer":
			target = &options.chainOptionsPeer
		case "node":
			target = &options.chainOptionsNode
		case "block-interval":
			target = &options.chainOptionsBlockInterval
		case "count":
			target = &options.chainOptionsCount
		case "spec":
			target = &options.chainOptionsSpec
		case "state":
			target = &options.chainOptionsState
		case "o", "output":
			target = &options.chainOptionsOutput
		case "call":
			target = &options.chainOptionsCall
		case "calls":
			target = &options.chainOptionsCalls
		case "log":
			target = &options.chainOptionsLog
		case "public-key":
			target = &options.chainOptionsPublicKey
		case "secret-key":
			target = &options.chainOptionsSecretKey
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
// the memory sizes cx runs with by default and the default step limit.
func chainSpecDefault() chain.Spec {
	return chain.Spec{
		SpecVersion:         chain.SpecVersionCurrent,
		SpecLanguageVersion: opcodetable.LanguageVersionCurrent,
		SpecHeapInitial:     opcodetable.HeapSizeInit,
		SpecHeapMax:         opcodetable.MaxHeapSize,
		SpecStackSize:       opcodetable.StackSize,
		SpecStepLimit:       chain.SpecStepLimitDefault,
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
	if code := chainCompile(options.chainOptionsRest); code != valuetypes.CXSuccess {
		return code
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

// chainKeyRun prints a new secp256k1 key pair for a chain publisher, as
// hex, one key per line.
func chainKeyRun() int {
	publicKey, secretKey := cipher.GenerateKeyPair()
	fmt.Printf("public_key %s\nsecret_key %s\n", publicKey.Hex(), secretKey.Hex())
	return valuetypes.CXSuccess
}

// chainCallsRead reads a file of calls, one per line in the form
// chain.CallText writes. Blank lines and lines starting with # are skipped.
func chainCallsRead(path string) ([]chain.Call, string) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err.Error()
	}
	var calls []chain.Call
	for number, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		call, problem := chain.CallParse(line)
		if problem != nil {
			return nil, fmt.Sprintf("%s:%d: %s", path, number+1, problem.RefusalMessage)
		}
		calls = append(calls, call)
	}
	return calls, ""
}

// chainCompile compiles the sources with the memory sizes of the spec
// already set, for genesis, publish, replay and a node. Each file is named
// by its base name, which the compiled program stores, so other paths to
// the same files compile the same program.
func chainCompile(sources []string) int {
	if len(sources) == 0 {
		return chainFail("the source files of the program are missing")
	}
	compileOptions, cxArgs, sourceCode, fileNames, start := runStart(sources)
	if !start {
		return valuetypes.CXCompilationError
	}
	if len(cxArgs) > 0 {
		return chainFail("a chain program takes no program arguments")
	}
	for index := range fileNames {
		fileNames[index] = filepath.Base(fileNames[index])
	}
	if !parseProgram(compileOptions, fileNames, sourceCode) {
		return valuetypes.CXCompilationError
	}
	return valuetypes.CXSuccess
}

// chainPublishRun runs genesis and the calls of --calls, signs an entry
// for each step with the key of --secret-key and writes the log.
func chainPublishRun(options chainOptions) int {
	spec, problem := chainSpecLoad(options)
	if problem != "" {
		return chainFail(problem)
	}
	if options.chainOptionsCalls == "" || options.chainOptionsSecretKey == "" {
		return chainFail("publish needs --calls and --secret-key")
	}
	calls, problem := chainCallsRead(options.chainOptionsCalls)
	if problem != "" {
		return chainFail(problem)
	}
	secretKeyText, err := os.ReadFile(options.chainOptionsSecretKey)
	if err != nil {
		return chainFail(err.Error())
	}
	secretKey, err := cipher.SecKeyFromHex(strings.TrimSpace(string(secretKeyText)))
	if err != nil {
		return chainFail("--secret-key: " + err.Error())
	}
	if code := chainCompile(options.chainOptionsRest); code != valuetypes.CXSuccess {
		return code
	}
	steps, entries, chainProblem := chain.LogPublish(astbuild.AST, spec, calls, secretKey)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalMessage)
	}
	output := options.chainOptionsOutput
	if output == "" {
		output = chainLogOutputDefault
	}
	if err := os.WriteFile(output, chain.LogWrite(entries), 0o644); err != nil {
		return chainFail(err.Error())
	}
	chainStepsPrint(steps)
	return valuetypes.CXSuccess
}

// chainReplayRun replays the log of --log from scratch and checks every
// entry against the public key of --public-key.
func chainReplayRun(options chainOptions) int {
	spec, problem := chainSpecLoad(options)
	if problem != "" {
		return chainFail(problem)
	}
	if options.chainOptionsLog == "" || options.chainOptionsPublicKey == "" {
		return chainFail("replay needs --log and --public-key")
	}
	publicKey, err := cipher.PubKeyFromHex(options.chainOptionsPublicKey)
	if err != nil {
		return chainFail("--public-key: " + err.Error())
	}
	content, err := os.ReadFile(options.chainOptionsLog)
	if err != nil {
		return chainFail(err.Error())
	}
	entries, chainProblem := chain.LogRead(content)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalMessage)
	}
	if code := chainCompile(options.chainOptionsRest); code != valuetypes.CXSuccess {
		return code
	}
	steps, chainProblem := chain.LogReplay(astbuild.AST, spec, entries, publicKey)
	chainStepsPrint(steps)
	if chainProblem != nil {
		fmt.Fprintf(os.Stderr, "cx chain: refused: %s\n", chainProblem.RefusalMessage)
		return chainExitRefused
	}
	return valuetypes.CXSuccess
}

// chainStepsPrint prints the sequence number, the step count and the state
// hash of each step, one per line.
func chainStepsPrint(steps []chain.Step) {
	for sequence, step := range steps {
		fmt.Printf("%d %d %x\n", sequence, step.StepStepCount, step.StepHash)
	}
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
  cx chain key
  cx chain publish --spec file --calls file --secret-key file [-o log] source-files
  cx chain replay --spec file --log file --public-key hex source-files
  cx chain fiber --secret-key file [-o fiber]
  cx chain node --spec file --fiber file --data-dir dir --port port --http port
        [--secret-key file] [--peer host:port] [--block-interval seconds] source-files
  cx chain call --node url --secret-key file [--wait] --call package.function [arguments]
  cx chain split --node url --secret-key file --count n [--wait]
  cx chain state --node url

Runs a CX program as the state of a chain, see docs/Chain.md.

spec      Prints a chain spec with this language version, the default
          memory sizes and the default step limit of a call.
genesis   Compiles the program, runs *init and main once and writes the
          state, chain.cxstate without -o. Prints the state hash.
apply     Loads the state, calls a function already in it with the
          arguments, and writes the next state over --state without -o.
          Prints the state hash. No code is added to the state.
key       Prints a new secp256k1 key pair for a publisher, as hex.
publish   Runs genesis and each call of --calls, one per line, and writes
          a log with one entry per step, signed with the secret key in
          the file --secret-key names. chain.cxlog without -o. Prints
          the sequence, step count and hash of each step.
replay    Runs the program and the calls of the log from scratch and
          checks every entry: the signature by --public-key, the order,
          both state hashes and the step count. Prints the sequence, step
          count and hash of each step, and exits with 64 at the first
          entry it refuses.
fiber     Writes the parameters of a new Skycoin fiber chain with the key of
          --secret-key as publisher, fiber.txt without -o.
node      Runs a node of the fiber chain that checks every block by running
          its calls, see docs/ChainOnSkycoin.md. With --secret-key it
          publishes the blocks. --http serves its CX state on 127.0.0.1.
call      Sends a call as a transaction signed with --secret-key, which
          burns its coin hours. --wait prints its steps, refusal code and
          the state hash after its block.
split     Splits the largest output of --secret-key into --count outputs.
state     Prints the CX state of a node.

The state hash is the sha256 of the state file, the canonical image of the
program and its memory.
`)
}
