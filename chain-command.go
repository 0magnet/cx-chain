package main

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/skycoin/skycoin/src/cipher"

	"github.com/skycoin/skycoin-cx/t0-cx-compiler-sourceargs"
	"github.com/skycoin/skycoin-cx/t0-cx-core-valuetypes"
	"github.com/skycoin/skycoin-cx/t0-cx-library-driver/t0-cx-runtime-hostpath"
	"github.com/skycoin/skycoin-cx/t0-cx-runtime-output"
	"github.com/skycoin/skycoin-cx/t1-cx-core-opcodetable"
	"github.com/skycoin/skycoin-cx/t10-cx-compiler-embedding"
	"github.com/skycoin/skycoin-cx/t3-cx-core-ast"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
	printer "github.com/skycoin/skycoin-cx/t4-cx-runtime-printer"
	core "github.com/skycoin/skycoin-cx/t5-cx-runtime-core"
	"github.com/skycoin/skycoin-cx/t9-cx-compiler-parsing"

	chain "github.com/skycoin/cx-chain/cx-chain.state"
)

// chainStateOutputDefault is the state file cx-chain genesis writes
// without -o.
const chainStateOutputDefault = "chain.cxstate"

// chainLogOutputDefault is the log cx-chain publish writes without -o.
const chainLogOutputDefault = "chain.cxlog"

// chainExitRefused is the exit code of cx-chain replay when it refuses an
// entry of the log.
const chainExitRefused = 64

// chainOptions holds the flags of cx-chain, each file flag a host path
// checked when it is parsed. chainOptionsRest are the arguments that are
// not its flags: the sources of genesis, or the call arguments of apply
// after --call.
type chainOptions struct {
	chainOptionsSpec      hostpath.PathFile
	chainOptionsState     hostpath.PathFile
	chainOptionsOutput    hostpath.PathFile
	chainOptionsCall      chain.CallFunctionReferenceText
	chainOptionsCalls     hostpath.PathFile
	chainOptionsLog       hostpath.PathFile
	chainOptionsPublicKey string
	chainOptionsSecretKey hostpath.PathFile
	chainOptionsHelp      bool
	chainOptionsRest      []string
}

func main() {
	os.Exit(chainRun(os.Args[1:]))
}

// chainRun runs cx-chain with args, the arguments after the command name,
// and returns the exit code.
func chainRun(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, chainUsageText)
		return valuetypes.CXCompilationError
	}
	options, problem := chainOptionsParse(args[1:])
	if options.chainOptionsHelp {
		fmt.Print(chainUsageText)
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
		return chainFail("cx-chain " + args[0] + " is cx-fiber " + args[0] + " of github.com/skycoin/skycoin-cx-fiber")
	case "help", "-h", "--help":
		fmt.Print(chainUsageText)
		return valuetypes.CXSuccess
	}
	return chainFail(fmt.Sprintf("unknown command %q, want genesis, apply, key, publish, replay or spec", args[0]))
}

// chainOptionsParse reads the flags of cx-chain from args. Every argument
// after the value of --call is an argument of the call.
func chainOptionsParse(args []string) (options chainOptions, problem string) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if !strings.HasPrefix(arg, "-") {
			options.chainOptionsRest = append(options.chainOptionsRest, arg)
			continue
		}
		flagName, flagValueText, valueGiven := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		var target *string
		var fileTarget *hostpath.PathFile
		switch flagName {
		case "h", "help":
			options.chainOptionsHelp = true
			continue
		case "spec":
			fileTarget = &options.chainOptionsSpec
		case "state":
			fileTarget = &options.chainOptionsState
		case "o", "output":
			fileTarget = &options.chainOptionsOutput
		case "call":
		case "calls":
			fileTarget = &options.chainOptionsCalls
		case "log":
			fileTarget = &options.chainOptionsLog
		case "public-key":
			target = &options.chainOptionsPublicKey
		case "secret-key":
			fileTarget = &options.chainOptionsSecretKey
		default:
			return options, fmt.Sprintf("unknown flag %s", arg)
		}
		if !valueGiven {
			if index+1 == len(args) {
				return options, fmt.Sprintf("flag %s needs a value", arg)
			}
			index++
			flagValueText = args[index]
		}
		if fileTarget != nil {
			chainFile, err := hostpath.PathFileNew(flagValueText)
			if err != nil {
				return options, fmt.Sprintf("flag %s: %v", strings.TrimSuffix(arg, "="+flagValueText), err)
			}
			*fileTarget = chainFile
			continue
		}
		if flagName == "call" {
			options.chainOptionsCall = chain.CallFunctionReferenceText(flagValueText)
			options.chainOptionsRest = append(options.chainOptionsRest, args[index+1:]...)
			break
		}
		*target = flagValueText
	}
	return options, ""
}

// chainSpecDefault is the spec cx-chain spec prints: this language version
// the memory sizes cx runs with by default and the default step limit.
func chainSpecDefault() chain.Spec {
	return chain.Spec{
		SpecVersion:         chain.SpecVersionCurrent,
		SpecLanguageVersion: opcodetable.LanguageVersionCurrent,
		SpecHeapInitial:     opcodetable.HeapSizeInit,
		SpecHeapMax:         opcodetable.HeapSizeMaxBytes,
		SpecStackSizeBytes:  opcodetable.StackSizeBytes,
		SpecStepLimit:       chain.SpecStepLimitDefault,
	}
}

// chainSpecLoad reads the spec file options names and sets the memory sizes
// of the run from it.
func chainSpecLoad(options chainOptions) (chain.Spec, string) {
	if options.chainOptionsSpec.Text() == "" {
		return chain.Spec{}, "--spec is missing, cx-chain spec prints one"
	}
	content, err := os.ReadFile(options.chainOptionsSpec.Text())
	if err != nil {
		return chain.Spec{}, err.Error()
	}
	spec, problem := chain.SpecRead(content)
	if problem != nil {
		return spec, string(problem.RefusalDescriptionText)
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
		return chainFail(chainProblem.RefusalDescriptionText)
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
	if options.chainOptionsState.Text() == "" || options.chainOptionsCall == "" {
		return chainFail("apply needs --state and --call")
	}
	state, err := os.ReadFile(options.chainOptionsState.Text())
	if err != nil {
		return chainFail(err.Error())
	}
	chainProgramPrepare()
	call := chain.Call{CallFunction: options.chainOptionsCall}
	for _, argument := range options.chainOptionsRest {
		call.CallArguments = append(call.CallArguments, chain.CallArgumentText(argument))
	}
	step, chainProblem := chain.StepApply(state, spec, call)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalDescriptionText)
	}
	return chainStepWrite(options, options.chainOptionsState.Text(), step)
}

// chainStepWrite writes the state of step to -o, or without it to
// outputDefaultText, the --state of apply or chainStateOutputDefault, and
// prints its hash.
func chainStepWrite(options chainOptions, outputDefaultText string, step chain.Step) int {
	outputText := outputDefaultText
	if options.chainOptionsOutput.Text() != "" {
		outputText = options.chainOptionsOutput.Text()
	}
	if err := os.WriteFile(outputText, step.StepState, 0o644); err != nil {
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
func chainCallsRead(callsFile hostpath.PathFile) ([]chain.Call, string) {
	content, err := os.ReadFile(callsFile.Text())
	if err != nil {
		return nil, err.Error()
	}
	var calls []chain.Call
	for lineIndex, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		call, problem := chain.CallParse(chain.CallLineText(line))
		if problem != nil {
			return nil, fmt.Sprintf("%s:%d: %s", callsFile.Text(), lineIndex+1, problem.RefusalDescriptionText)
		}
		calls = append(calls, call)
	}
	return calls, ""
}

// chainProgramPrepare makes astbuild.AST a new program as cx makes it
// before it parses, with the memory sizes of the spec already set: the
// default libraries, the batch output mode and the auto executor.
func chainProgramPrepare() {
	core.ExecutorMemoryLimitsClamp()
	embedding.LibrariesPrepare()
	astbuild.AST = embedding.ProgramNew()
	astbuild.AST.ProgramLibrariesEnabled = embedding.LibrariesDefault()
	mode, _ := output.ModeByName("batch")
	astbuild.AST.ProgramOutputMode = mode
	astbuild.AST.CxIrState.CxIrStateCompileTarget.CompileTargetExecutor = core.ExecutorAuto
}

// chainCompileTargetSet makes the compile of astbuild.AST the same on every
// node: #if reads no fact of the host, no library is enabled, and every
// import is one of the files given, never CXPATH.
func chainCompileTargetSet() {
	astbuild.AST.CxIrState.CxIrStateCompileTarget.CompileTargetHostIndependent = true
	astbuild.AST.CxIrState.CxIrStateCompileTarget.CompileTargetSourcesClosed = true
}

// chainSourceTextsRead reads every file of sourceCode and closes it.
func chainSourceTextsRead(sourceCode []*os.File) ([]string, error) {
	texts := make([]string, len(sourceCode))
	var problem error
	for index, file := range sourceCode {
		text, err := io.ReadAll(file)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil && problem == nil {
			problem = err
		}
		texts[index] = string(text)
	}
	return texts, problem
}

// chainCompile compiles the sources with the memory sizes of the spec
// already set, for genesis, publish and replay. Each file is named by its
// path below the directory that holds them all and compiled in the order of
// that name, see chain.SourcesCanonical, so the same tree at another path
// or given in another order compiles the same program.
func chainCompile(sources []string) int {
	if len(sources) == 0 {
		return chainFail("the source files of the program are missing")
	}
	cxArgs, sourceFiles, sourceCode, err := sourceargs.ProjectDirectoryParse(sources, true, hostpath.SourceFileInDirectoryNew)
	if err != nil {
		return chainFail(err.Error())
	}
	texts, err := chainSourceTextsRead(sourceCode)
	if err != nil {
		return chainFail(err.Error())
	}
	if len(cxArgs) > 0 {
		return chainFail("a chain program takes no program arguments")
	}
	chainProgramPrepare()
	chainCompileTargetSet()
	canonical, err := chain.SourcesCanonical(sourceFiles)
	if err != nil {
		return chainFail(err.Error())
	}
	files := slices.Clone(texts)
	fileNames := make([]ast.CXSourceFilePathText, len(canonical))
	for index, source := range canonical {
		fileNames[index], texts[index] = source.SourceName, files[source.SourceIndex]
	}
	if err := chainSourcesCompile(fileNames, texts); err != nil {
		if err != parsing.ErrCompilation {
			fmt.Println("error:", err)
		}
		return valuetypes.CXCompilationError
	}
	return valuetypes.CXSuccess
}

// chainSourcesCompile compiles sources, named by fileNames, into
// astbuild.AST with its *init, as the cx command compiles its files.
func chainSourcesCompile(fileNames []ast.CXSourceFilePathText, sources []string) error {
	embedding.CompilerStateReset(astbuild.AST)
	if err := parsing.SourceStringsParse(sources, fileNames); err != nil {
		return err
	}
	if _, err := astbuild.AST.FunctionGet(astbuild.AST.CxIrState.CxIrStateNameMain, astbuild.AST.CxIrState.CxIrStateNameMain); err != nil {
		embedding.MainPackageAdd(astbuild.AST)
	}
	if err := parsing.SysInitFunctionAdd(astbuild.AST); err != nil {
		return fmt.Errorf("initializing *init: %w", err)
	}
	astbuild.LineNo = 0
	if astbuild.AST.CxIrState.CompileErrorList.CompileErrorListFailed {
		printer.CompileErrorsPrint(astbuild.AST)
		return parsing.ErrCompilation
	}
	return nil
}

// chainPublishRun runs genesis and the calls of --calls, signs an entry
// for each step with the key of --secret-key and writes the log.
func chainPublishRun(options chainOptions) int {
	spec, problem := chainSpecLoad(options)
	if problem != "" {
		return chainFail(problem)
	}
	if options.chainOptionsCalls.Text() == "" || options.chainOptionsSecretKey.Text() == "" {
		return chainFail("publish needs --calls and --secret-key")
	}
	calls, problem := chainCallsRead(options.chainOptionsCalls)
	if problem != "" {
		return chainFail(problem)
	}
	secretKeyText, err := os.ReadFile(options.chainOptionsSecretKey.Text())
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
		return chainFail(chainProblem.RefusalDescriptionText)
	}
	outputText := options.chainOptionsOutput.Text()
	if outputText == "" {
		outputText = chainLogOutputDefault
	}
	if err := os.WriteFile(outputText, chain.LogWrite(entries), 0o644); err != nil {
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
	if options.chainOptionsLog.Text() == "" || options.chainOptionsPublicKey == "" {
		return chainFail("replay needs --log and --public-key")
	}
	publicKey, err := cipher.PubKeyFromHex(options.chainOptionsPublicKey)
	if err != nil {
		return chainFail("--public-key: " + err.Error())
	}
	content, err := os.ReadFile(options.chainOptionsLog.Text())
	if err != nil {
		return chainFail(err.Error())
	}
	entries, chainProblem := chain.LogRead(content)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalDescriptionText)
	}
	if code := chainCompile(options.chainOptionsRest); code != valuetypes.CXSuccess {
		return code
	}
	steps, chainProblem := chain.LogReplay(astbuild.AST, spec, entries, publicKey)
	chainStepsPrint(steps)
	if chainProblem != nil {
		fmt.Fprintf(os.Stderr, "cx-chain: refused: %s\n", chainProblem.RefusalDescriptionText)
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

func chainFail[ProblemText ~string](failureText ProblemText) int {
	fmt.Fprintf(os.Stderr, "cx-chain: %s\n", failureText)
	return valuetypes.CXCompilationError
}

// chainUsageText is the help of cx-chain.
const chainUsageText = `Usage of cx-chain, which runs a CX program as the state of a chain, see
docs/Chain.md:

  cx-chain spec
  cx-chain genesis --spec file [-o state] source-files
  cx-chain apply --spec file --state file [-o state] --call package.function [arguments]
  cx-chain key
  cx-chain publish --spec file --calls file --secret-key file [-o log] source-files
  cx-chain replay --spec file --log file --public-key hex source-files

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

Flags:
  --spec file          the chain spec, as cx-chain spec prints it
  --state file         the state apply loads
  -o, --output file    the state or log to write
  --call package.function
                       the function apply calls, every argument after it
                       is an argument of the call
  --calls file         the calls publish runs, one per line
  --log file           the log replay checks
  --public-key hex     the publisher key that signed every entry replay checks
  --secret-key file    the file that holds the secret key publish signs with
  -h, --help           print this help

The fiber, node, call, split and state commands of a chain on a Skycoin
fiber chain are in cx-fiber, github.com/skycoin/skycoin-cx-fiber.

The state hash is the sha256 of the state file, the canonical image of the
program and its memory.
`
