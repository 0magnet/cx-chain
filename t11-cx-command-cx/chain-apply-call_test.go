package cx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestIntegrationChainApplyCall checks that cx chain apply calls the
// function --call names, in both spellings, with the arguments after it.
func TestIntegrationChainApplyCall(t *testing.T) {
	dir := t.TempDir()
	source, err := os.ReadFile(filepath.Join(chainTestExamples, "counter.cx"))
	if err != nil {
		t.Fatal(err)
	}
	sourceFilePathFilesWrite(t, dir, map[string]string{"counter.cx": string(source)})
	spec, succeeded := sourceFilePathRun(t, dir, nil, "chain", "spec")
	if !succeeded {
		t.Fatalf("cx chain spec failed:\n%s", spec)
	}
	sourceFilePathFilesWrite(t, dir, map[string]string{"chain.spec": spec})
	if output, succeeded := sourceFilePathRun(t, dir, nil, "chain", "genesis", "--spec", "chain.spec", "counter.cx"); !succeeded {
		t.Fatalf("cx chain genesis failed:\n%s", output)
	}
	for _, c := range []struct {
		arguments []string
		want      string
	}{
		{[]string{"--call", "bc.addCounter", "5"}, "Blockchain counter: 5\n"},
		{[]string{"--call=bc.incCounter"}, "Blockchain counter: 6\n"},
		{[]string{"--call=bc.addCounter", "10"}, "Blockchain counter: 16\n"},
	} {
		arguments := append([]string{"chain", "apply", "--spec", "chain.spec", "--state", "chain.cxstate"}, c.arguments...)
		output, succeeded := sourceFilePathRun(t, dir, nil, arguments...)
		if !succeeded || !strings.HasPrefix(output, c.want) {
			t.Errorf("cx %s succeeded %v, printed\n%s\nwant it to start with %q", strings.Join(arguments, " "), succeeded, output, c.want)
		}
	}
}
