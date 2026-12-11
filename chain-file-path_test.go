package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// commandFilePathRefusalWant is the refusal of the host path "café".
const commandFilePathRefusalWant = "path \"café\" holds byte 0xc3 at offset 3"

// Every file flag of cx-chain is refused when it is not a host path naming
// a file, in both spellings. Without -o, genesis writes chain.cxstate, apply
// writes over --state and publish writes chain.cxlog, and -o wins over each.
func TestIntegrationChainFilePathAscii(t *testing.T) {
	dir := t.TempDir()
	source, err := os.ReadFile(filepath.Join(chainTestExamples, "counter.cx"))
	if err != nil {
		t.Fatal(err)
	}
	sourceFilePathFilesWrite(t, dir, map[string]string{"counter.cx": string(source), "counter.calls": "bc.incCounter\nbc.addCounter 10\n"})
	spec, succeeded := sourceFilePathRun(t, dir, "spec")
	if !succeeded {
		t.Fatalf("cx-chain spec failed:\n%s", spec)
	}
	keys, succeeded := sourceFilePathRun(t, dir, "key")
	keyFields := strings.Fields(keys)
	if !succeeded || len(keyFields) != 4 {
		t.Fatalf("cx-chain key succeeded %v, printed\n%s", succeeded, keys)
	}
	sourceFilePathFilesWrite(t, dir, map[string]string{"chain.spec": spec, "secret.key": keyFields[3]})

	for _, refusal := range []struct {
		arguments []string
		want      string
	}{
		{[]string{"genesis", "--spec", "caf\u00e9", "counter.cx"}, "flag --spec: " + commandFilePathRefusalWant},
		{[]string{"apply", "--spec", "chain.spec", "--state=caf\u00e9", "--call", "bc.incCounter"}, "flag --state: " + commandFilePathRefusalWant},
		{[]string{"genesis", "--spec", "chain.spec", "-o", "caf\u00e9", "counter.cx"}, "flag -o: " + commandFilePathRefusalWant},
		{[]string{"genesis", "--spec", "chain.spec", "--output", "states/", "counter.cx"}, "flag --output: path \"states/\" names a directory"},
		{[]string{"publish", "--spec", "chain.spec", "--calls", "caf\u00e9", "--secret-key", "secret.key", "counter.cx"}, "flag --calls: " + commandFilePathRefusalWant},
		{[]string{"publish", "--spec", "chain.spec", "--calls", "counter.calls", "--secret-key", strings.Repeat("k", 256), "counter.cx"}, "flag --secret-key: path of 256 bytes is longer than 255"},
		{[]string{"replay", "--spec", "chain.spec", "--log=caf\u00e9", "--public-key", keyFields[1], "counter.cx"}, "flag --log: " + commandFilePathRefusalWant},
	} {
		output, succeeded := sourceFilePathRun(t, dir, refusal.arguments...)
		if succeeded || !strings.Contains(output, refusal.want) {
			t.Errorf("cx-chain %s succeeded %v, printed\n%s\nwant a refusal naming %q", strings.Join(refusal.arguments, " "), succeeded, output, refusal.want)
		}
	}

	chainRun := func(arguments ...string) string {
		t.Helper()
		output, succeeded := sourceFilePathRun(t, dir, arguments...)
		if !succeeded {
			t.Fatalf("cx-chain %s failed:\n%s", strings.Join(arguments, " "), output)
		}
		return output
	}
	fileRead := func(fileName string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(dir, fileName))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	chainRun("genesis", "--spec", "chain.spec", "counter.cx")
	genesis := fileRead("chain.cxstate")
	chainRun("genesis", "--spec", "chain.spec", "-o", "genesis.cxstate", "counter.cx")
	if fileRead("genesis.cxstate") != genesis {
		t.Error("genesis -o wrote another state than genesis without it")
	}
	chainRun("apply", "--spec", "chain.spec", "--state", "genesis.cxstate", "-o", "next.cxstate", "--call", "bc.incCounter")
	if fileRead("genesis.cxstate") != genesis || fileRead("next.cxstate") == genesis {
		t.Error("apply -o changed --state or did not write the next state to -o")
	}
	chainRun("apply", "--spec", "chain.spec", "--state", "genesis.cxstate", "--call", "bc.incCounter")
	if fileRead("genesis.cxstate") != fileRead("next.cxstate") {
		t.Error("apply without -o did not write the next state over --state")
	}
	chainRun("publish", "--spec", "chain.spec", "--calls", "counter.calls", "--secret-key", "secret.key", "counter.cx")
	chainRun("publish", "--spec", "chain.spec", "--calls", "counter.calls", "--secret-key", "secret.key", "-o", "other.cxlog", "counter.cx")
	// The signatures differ between runs, so each log is checked by its replay.
	for _, logFileName := range []string{"chain.cxlog", "other.cxlog"} {
		if replayed := chainRun("replay", "--spec", "chain.spec", "--log", logFileName, "--public-key", keyFields[1], "counter.cx"); !strings.Contains(replayed, "Blockchain counter: 11") {
			t.Errorf("cx-chain replay of %s printed\n%s\nwant the counter at 11", logFileName, replayed)
		}
	}
}

// cx-chain names each file of a program by its path below the directory
// that holds them all, and an error names the file it is in.
func TestIntegrationSourceFileChainNames(t *testing.T) {
	dir := t.TempDir()
	sourceFilePathFilesWrite(t, dir, map[string]string{
		"bank/main.cx":          "package main\n\nfunc main() {\n\tvar broken i32 = undefinedMain\n}\n",
		"bank/ledger/ledger.cx": "package ledger\n\nfunc Broken() {\n\tvar broken i32 = undefinedName\n}\n",
	})
	spec, succeeded := sourceFilePathRun(t, dir, "spec")
	if !succeeded {
		t.Fatalf("cx-chain spec failed:\n%s", spec)
	}
	sourceFilePathFilesWrite(t, dir, map[string]string{"chain.spec": spec})
	output, succeeded := sourceFilePathRun(t, dir, "genesis", "--spec", "chain.spec", filepath.Join("bank", "main.cx"), filepath.Join("bank", "ledger", "ledger.cx"))
	if succeeded || !strings.Contains(output, "ledger/ledger.cx:4") || !strings.Contains(output, "error: main.cx:4") {
		t.Errorf("cx-chain genesis succeeded %v, printed\n%s\nwant an error in ledger/ledger.cx:4 and main.cx:4", succeeded, output)
	}
}
