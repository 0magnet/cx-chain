package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skycoin/skycoin-cx/t3-cx-core-ast"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
)

// TestMain runs cx-chain itself when CX_CHAIN_TEST_RUN_MAIN is set, so a
// test can run the command as a process of the test binary.
func TestMain(m *testing.M) {
	if os.Getenv("CX_CHAIN_TEST_RUN_MAIN") == "1" {
		os.Exit(chainRun(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// initProgram makes astbuild.AST a new program with the libraries, as
// cx-chain does before it compiles.
func initProgram() {
	chainProgramPrepare()
}

// compileRunSources compiles sources, named by names, into astbuild.AST.
func compileRunSources(tb testing.TB, names []string, sources []string) {
	tb.Helper()
	if astbuild.AST == nil {
		chainProgramPrepare()
	}
	fileNames := make([]ast.CXSourceFilePathText, len(names))
	for index, name := range names {
		fileNames[index] = ast.CXSourceFilePathText(name)
	}
	if err := chainSourcesCompile(fileNames, sources); err != nil {
		tb.Fatalf("%s: %v", names, err)
	}
	astbuild.AST.CxIrState.CxIrStateMngGrowBoundary()
	astbuild.AST.CxIrState.StringPool.StringPoolFreeze()
}

// captureStdout returns what fn prints to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	done := make(chan []byte)
	go func() {
		printed, readErr := io.ReadAll(r)
		if readErr != nil {
			t.Error(readErr)
		}
		done <- printed
	}()
	defer func() { os.Stdout = stdout }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return string(<-done)
}

// sourceFilePathFilesWrite writes files, named by slash paths below dir.
func sourceFilePathFilesWrite(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for pathText, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(pathText))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// sourceFilePathRun runs cx-chain with arguments in dir. It returns what
// cx-chain printed and whether it succeeded.
func sourceFilePathRun(t *testing.T, dir string, arguments ...string) (string, bool) {
	t.Helper()
	command := exec.Command(os.Args[0], arguments...)
	command.Dir = dir
	command.Env = append(os.Environ(), "CX_CHAIN_TEST_RUN_MAIN=1")
	output, err := command.CombinedOutput()
	var exitError *exec.ExitError
	if err != nil && !errors.As(err, &exitError) {
		t.Fatalf("cx-chain %s: %v\n%s", strings.Join(arguments, " "), err, output)
	}
	return string(output), err == nil
}
