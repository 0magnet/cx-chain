//go:build !js && !wasip1 && !tinygo

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skycoin/skycoin/src/cipher"
	"github.com/skycoin/skycoin/src/coin"
	"github.com/skycoin/skycoin/src/visor"

	textsections "github.com/skycoin/skycoin-cx/t0-cx-core-textsections"
	chain "github.com/skycoin/skycoin-cx/t5-cx-runtime-chain"
	fiberchain "github.com/skycoin/skycoin-cx/t6-cx-runtime-fiberchain"
)

// chainTestNodeTamperEnv makes a node started by the tests a publisher that
// writes a wrong state hash into every receipt and skips its own check.
const chainTestNodeTamperEnv = "CX_TEST_CHAIN_NODE_TAMPER"

// chainTestNodeMainAdjust sets chainNodeAdjust in a child the tests start
// as a tampering publisher. TestMain calls it before main.
func chainTestNodeMainAdjust() {
	if os.Getenv(chainTestNodeTamperEnv) != "1" {
		return
	}
	chainNodeAdjust = func(config *visor.Config, ledger *fiberchain.Ledger) {
		receiptKey, err := fiberchain.ReceiptKey(config.BlockchainSeckey)
		if err != nil {
			panic(err)
		}
		finish := config.BlockBodyFinish
		config.BlockBodyFinish = func(head *coin.SignedBlock, txns coin.Transactions) (coin.Transactions, error) {
			body, err := finish(head, txns)
			if err != nil || len(body) == 0 {
				return body, err
			}
			if kind, _, cx := fiberchain.PayloadRead(&body[len(body)-1]); cx && kind == fiberchain.PayloadKindReceipt {
				body[len(body)-1], err = chainTestReceiptTamper(body[len(body)-1], receiptKey)
			}
			return body, err
		}
		config.BlockCheck = func(b coin.SignedBlock) error {
			ledger.BlockCheck(b) //nolint:errcheck,gosec // the tampering publisher executes its own blocks anyway
			return nil
		}
	}
}

// chainTestReceiptTamper returns receipt with the first byte of its state
// hash changed, signed again with receiptKey.
func chainTestReceiptTamper(receipt coin.Transaction, receiptKey cipher.SecKey) (coin.Transaction, error) {
	_, payload, _ := fiberchain.PayloadRead(&receipt)
	decoded, err := fiberchain.ReceiptDecode(payload)
	if err != nil {
		return receipt, err
	}
	decoded.ReceiptStateHash[0] ^= 0xff
	data, err := fiberchain.PayloadOutputsMake(fiberchain.PayloadKindReceipt, fiberchain.ReceiptEncode(decoded))
	if err != nil {
		return receipt, err
	}
	var tampered coin.Transaction
	tampered.In = receipt.In
	tampered.Out = append([]coin.TransactionOutput{receipt.Out[0]}, data...)
	if err := tampered.SignInputs([]cipher.SecKey{receiptKey}); err != nil {
		return receipt, err
	}
	return tampered, tampered.UpdateHeader()
}

// chainTestFiber is a fiber chain run in the test process: the ledgers of
// the publisher and of a peer, the publisher key, the blocks so far and the
// outputs of the key that are not spent.
type chainTestFiber struct {
	chainTestFiberSpec      chain.Spec
	chainTestFiberGenesis   chain.Step
	chainTestFiberConfig    fiberchain.LedgerConfig
	chainTestFiberPublisher *fiberchain.Ledger
	chainTestFiberPeer      *fiberchain.Ledger
	chainTestFiberKey       cipher.SecKey
	chainTestFiberBlocks    []coin.SignedBlock
	chainTestFiberOutputs   coin.UxArray
}

// chainTestFiberStart compiles the chain example name, makes the genesis
// block and publishes the genesis entry.
func chainTestFiberStart(t *testing.T, spec chain.Spec, name string) *chainTestFiber {
	t.Helper()
	genesis, _ := chainTestGenesis(t, spec, name)
	source, err := os.ReadFile(filepath.Join(chainTestExamples, name))
	if err != nil {
		t.Fatal(err)
	}
	fiber := &chainTestFiber{chainTestFiberSpec: spec, chainTestFiberGenesis: genesis}
	_, fiber.chainTestFiberKey = cipher.GenerateKeyPair()
	fiber.chainTestFiberConfig = fiberchain.LedgerConfig{
		LedgerConfigSpec:         spec,
		LedgerConfigSpecText:     chain.SpecWrite(spec),
		LedgerConfigProgramHash:  fiberchain.ProgramHash([]string{name}, [][]byte{source}),
		LedgerConfigGenesis:      genesis,
		LedgerConfigBurnFactor:   10,
		LedgerConfigBlockSizeMax: 32768,
	}
	fiber.chainTestFiberPeer = chainTestLedger(t, fiber.chainTestFiberConfig)
	publisherConfig := fiber.chainTestFiberConfig
	publisherConfig.LedgerConfigPublisherKey = fiber.chainTestFiberKey
	fiber.chainTestFiberPublisher = chainTestLedger(t, publisherConfig)
	genesisBlock, err := coin.NewGenesisBlock(cipher.MustAddressFromSecKey(fiber.chainTestFiberKey), chainNodeCoinsDefault, 1_700_000_000)
	if err != nil {
		t.Fatal(err)
	}
	signed := coin.SignedBlock{Block: *genesisBlock}
	for _, ledger := range []*fiberchain.Ledger{fiber.chainTestFiberPublisher, fiber.chainTestFiberPeer} {
		if err := ledger.BlockCheck(signed); err != nil {
			t.Fatal(err)
		}
	}
	fiber.chainTestFiberBlocks = []coin.SignedBlock{signed}
	entry, err := fiber.chainTestFiberPublisher.GenesisEntryMake(signed, signed.Time())
	if err != nil {
		t.Fatal(err)
	}
	if err := entry.Verify(); err != nil {
		t.Fatalf("the genesis entry does not verify: %v", err)
	}
	block := fiber.chainTestFiberPublish(t, coin.Transactions{entry})
	funds, err := coin.CreateUnspent(block.Head, entry, 1)
	if err != nil {
		t.Fatal(err)
	}
	fiber.chainTestFiberOutputs = coin.UxArray{funds}
	return fiber
}

// chainTestLedger returns a new ledger with config.
func chainTestLedger(t *testing.T, config fiberchain.LedgerConfig) *fiberchain.Ledger {
	t.Helper()
	ledger, err := fiberchain.LedgerNew(config)
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

// chainTestFiberBlockMake returns the block after parent with txns.
func chainTestFiberBlockMake(parent coin.SignedBlock, txns coin.Transactions) coin.SignedBlock {
	body := coin.BlockBody{Transactions: txns}
	return coin.SignedBlock{Block: coin.Block{Head: coin.BlockHeader{BkSeq: parent.Seq() + 1, Time: parent.Time() + 10, PrevHash: parent.HashHeader(), BodyHash: body.Hash()}, Body: body}}
}

// chainTestFiberHead returns the last block of fiber.
func (fiber *chainTestFiber) chainTestFiberHead() coin.SignedBlock {
	return fiber.chainTestFiberBlocks[len(fiber.chainTestFiberBlocks)-1]
}

// chainTestFiberPublish makes the next block of txns as the publisher does
// and checks it on both ledgers.
func (fiber *chainTestFiber) chainTestFiberPublish(t *testing.T, txns coin.Transactions) coin.SignedBlock {
	t.Helper()
	head := fiber.chainTestFiberHead()
	body, err := fiber.chainTestFiberPublisher.BlockBodyFinish(&head, txns)
	if err != nil {
		t.Fatal(err)
	}
	block := chainTestFiberBlockMake(head, body)
	for _, ledger := range []*fiberchain.Ledger{fiber.chainTestFiberPublisher, fiber.chainTestFiberPeer} {
		if err := ledger.BlockCheck(block); err != nil {
			t.Fatal(err)
		}
	}
	fiber.chainTestFiberBlocks = append(fiber.chainTestFiberBlocks, block)
	return block
}

// chainTestFiberSplit splits the largest output of the key into count
// outputs in a block of its own, which needs no receipt.
func (fiber *chainTestFiber) chainTestFiberSplit(t *testing.T, count int) {
	t.Helper()
	funds := fiber.chainTestFiberOutputs[0]
	hours, err := funds.CoinHours(fiber.chainTestFiberHead().Time())
	if err != nil {
		t.Fatal(err)
	}
	split, err := fiberchain.TransactionSplitMake(funds.Hash(), funds.Body.Coins, hours, fiber.chainTestFiberKey, count, 10)
	if err != nil {
		t.Fatal(err)
	}
	block := fiber.chainTestFiberPublish(t, coin.Transactions{split})
	if len(block.Body.Transactions) != 1 {
		t.Fatalf("a block without calls has %d transactions, want 1", len(block.Body.Transactions))
	}
	fiber.chainTestFiberOutputs = coin.CreateUnspents(block.Head, split)
}

// chainTestFiberCalls returns a call transaction for each text, each from
// its own output of the key.
func (fiber *chainTestFiber) chainTestFiberCalls(t *testing.T, texts []string) coin.Transactions {
	t.Helper()
	var txns coin.Transactions
	for index, text := range texts {
		output := fiber.chainTestFiberOutputs[index]
		hours, err := output.CoinHours(fiber.chainTestFiberHead().Time())
		if err != nil {
			t.Fatal(err)
		}
		txn, err := fiberchain.TransactionCallMake(output.Hash(), output.Body.Coins, hours, fiber.chainTestFiberKey, text, 10)
		if err != nil {
			t.Fatal(err)
		}
		txns = append(txns, txn)
	}
	return txns
}

// chainTestFiberReference returns the state hash the calls of texts reach
// from genesis with chain.StepApply alone.
func (fiber *chainTestFiber) chainTestFiberReference(t *testing.T, texts []string) [32]byte {
	t.Helper()
	step := fiber.chainTestFiberGenesis
	for _, text := range texts {
		call, problem := chain.CallParse(text)
		if problem == nil {
			step, problem = chain.StepApply(step.StepState, fiber.chainTestFiberSpec, call)
		}
		if problem != nil {
			t.Fatalf("reference %q: %s", text, problem.RefusalMessage)
		}
	}
	return step.StepHash
}

// chainTestFiberResults checks that both ledgers hold block with the same
// state hash, want and the refusal codes of codes, and returns the block.
func (fiber *chainTestFiber) chainTestFiberResults(t *testing.T, block coin.SignedBlock, want [32]byte, codes []chain.RefusalCode) fiberchain.LedgerBlock {
	t.Helper()
	published, foundA := fiber.chainTestFiberPublisher.BlockFind(block.HashHeader())
	checked, foundB := fiber.chainTestFiberPeer.BlockFind(block.HashHeader())
	if !foundA || !foundB {
		t.Fatal("a ledger lacks the block")
	}
	if published.LedgerBlockStateHash != want || checked.LedgerBlockStateHash != want {
		t.Fatalf("the publisher reaches %x and the peer %x, the reference %x", published.LedgerBlockStateHash, checked.LedgerBlockStateHash, want)
	}
	if len(checked.LedgerBlockCalls) != len(codes) {
		t.Fatalf("the block has %d calls, want %d", len(checked.LedgerBlockCalls), len(codes))
	}
	for index, call := range checked.LedgerBlockCalls {
		if call.LedgerCallResult.CallResultRefusalCode != codes[index] {
			t.Errorf("call %q: refusal code %d (%s), want %d", call.LedgerCallText, call.LedgerCallResult.CallResultRefusalCode, call.LedgerCallMessage, codes[index])
		}
	}
	return checked
}

// TestChainFiberLedgerCalls runs calls of the counter in one block, two
// of them refused, on the ledgers of a publisher and a peer. The block ends
// with the receipt, both reach the hash of the accepted calls alone, and the
// calls run in block order.
func TestChainFiberLedgerCalls(t *testing.T) {
	fiber := chainTestFiberStart(t, chainSpecDefault(), "counter.cx")
	texts := []string{"bc.addCounter 10", "bc.missing", "bc.incCounter", "bc.addCounter x", "bc.addCounter 5"}
	fiber.chainTestFiberSplit(t, len(texts))
	var block coin.SignedBlock
	captureStdout(t, func() { block = fiber.chainTestFiberPublish(t, fiber.chainTestFiberCalls(t, texts)) })
	if len(block.Body.Transactions) != len(texts)+1 {
		t.Fatalf("the block has %d transactions, want the calls and the receipt", len(block.Body.Transactions))
	}
	if kind, _, cx := fiberchain.PayloadRead(&block.Body.Transactions[len(texts)]); !cx || kind != fiberchain.PayloadKindReceipt {
		t.Fatal("the block does not end with the receipt")
	}
	if err := block.Body.Transactions[len(texts)].Verify(); err != nil {
		t.Fatalf("the receipt does not verify: %v", err)
	}
	want := fiber.chainTestFiberReference(t, []string{"bc.addCounter 10", "bc.incCounter", "bc.addCounter 5"})
	checked := fiber.chainTestFiberResults(t, block, want, []chain.RefusalCode{0, chain.RefusalCodeCall, 0, chain.RefusalCodeCall, 0})
	if checked.LedgerBlockPreviousHash != fiber.chainTestFiberGenesis.StepHash {
		t.Fatalf("the block starts from %x, genesis is %x", checked.LedgerBlockPreviousHash, fiber.chainTestFiberGenesis.StepHash)
	}
}

// TestChainFiberLedgerFaults includes a call that faults and one that
// reaches step_limit. Both stay in the block with their refusal code, and
// the state is that of the other calls.
func TestChainFiberLedgerFaults(t *testing.T) {
	spec := chainSpecDefault()
	spec.SpecStepLimit = 100_000
	fiber := chainTestFiberStart(t, spec, "fault.cx")
	texts := []string{"bc.divide 5", "bc.divide 0", "bc.spin", "bc.divide 4"}
	fiber.chainTestFiberSplit(t, len(texts))
	var block coin.SignedBlock
	captureStdout(t, func() { block = fiber.chainTestFiberPublish(t, fiber.chainTestFiberCalls(t, texts)) })
	want := fiber.chainTestFiberReference(t, []string{"bc.divide 5", "bc.divide 4"})
	checked := fiber.chainTestFiberResults(t, block, want, []chain.RefusalCode{0, chain.RefusalCodeRun, chain.RefusalCodeStepLimit, 0})
	if steps := checked.LedgerBlockCalls[2].LedgerCallResult.CallResultStepCount; steps <= spec.SpecStepLimit {
		t.Fatalf("bc.spin took %d steps, want more than the step limit %d", steps, spec.SpecStepLimit)
	}
}

// TestChainFiberLedgerRefused refuses a block whose receipt has a wrong
// state hash or is missing, a plain spend of the receipt output, a genesis
// entry with another spec and a call before the genesis entry. A receipt
// that is not last passes.
func TestChainFiberLedgerRefused(t *testing.T) {
	fiber := chainTestFiberStart(t, chainSpecDefault(), "counter.cx")
	fiber.chainTestFiberSplit(t, 2)
	head := fiber.chainTestFiberHead()
	var body coin.Transactions
	captureStdout(t, func() {
		var err error
		body, err = fiber.chainTestFiberPublisher.BlockBodyFinish(&head, fiber.chainTestFiberCalls(t, []string{"bc.incCounter", "bc.addCounter 3"}))
		if err != nil {
			t.Fatal(err)
		}
	})
	receiptKey, err := fiberchain.ReceiptKey(fiber.chainTestFiberKey)
	if err != nil {
		t.Fatal(err)
	}
	tampered, err := chainTestReceiptTamper(body[len(body)-1], receiptKey)
	if err != nil {
		t.Fatal(err)
	}
	headBlock, _ := fiber.chainTestFiberPublisher.BlockFind(head.HashHeader())
	receiptOutput := headBlock.LedgerBlockReceiptOutput
	receiptHours, err := receiptOutput.CoinHours(head.Time())
	if err != nil {
		t.Fatal(err)
	}
	plain, err := fiberchain.TransactionPay(receiptOutput.Hash(), receiptOutput.Body.Coins, receiptHours, receiptKey, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		body  coin.Transactions
		error string
	}{
		"wrong state hash": {append(append(coin.Transactions{}, body[:len(body)-1]...), tampered), "the receipt says"},
		"no receipt":       {body[:len(body)-1], "no receipt"},
		"plain spend":      {append(append(coin.Transactions{}, body[:len(body)-1]...), plain), "is not a receipt"},
	}
	for name, refused := range cases {
		peer := chainTestLedger(t, fiber.chainTestFiberConfig)
		for _, block := range fiber.chainTestFiberBlocks {
			if err := peer.BlockCheck(block); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		captureStdout(t, func() { err = peer.BlockCheck(chainTestFiberBlockMake(head, refused.body)) })
		if err == nil || !strings.Contains(err.Error(), refused.error) {
			t.Errorf("%s: %v, want %q", name, err, refused.error)
		}
	}
	first := chainTestLedger(t, fiber.chainTestFiberConfig)
	for _, block := range fiber.chainTestFiberBlocks {
		if err := first.BlockCheck(block); err != nil {
			t.Fatal(err)
		}
	}
	captureStdout(t, func() {
		err = first.BlockCheck(chainTestFiberBlockMake(head, append(coin.Transactions{body[len(body)-1]}, body[:len(body)-1]...)))
	})
	if err != nil {
		t.Errorf("a block that holds the receipt first, as a sort by fee can leave it: %v", err)
	}
	other := fiber.chainTestFiberConfig
	other.LedgerConfigSpecText = append([]byte("# another chain\n"), other.LedgerConfigSpecText...)
	peer := chainTestLedger(t, other)
	if err := peer.BlockCheck(fiber.chainTestFiberBlocks[0]); err != nil {
		t.Fatal(err)
	}
	if err := peer.BlockCheck(fiber.chainTestFiberBlocks[1]); err == nil || !strings.Contains(err.Error(), "chain spec") {
		t.Errorf("a genesis entry with another spec: %v", err)
	}
	early := chainTestLedger(t, fiber.chainTestFiberConfig)
	if err := early.BlockCheck(fiber.chainTestFiberBlocks[0]); err != nil {
		t.Fatal(err)
	}
	if err := early.BlockCheck(chainTestFiberBlockMake(fiber.chainTestFiberBlocks[0], body[:1])); err == nil || !strings.Contains(err.Error(), "before the genesis entry") {
		t.Errorf("a call before the genesis entry: %v", err)
	}
}

// chainTestNode is a cx chain node the test runs as a child process.
type chainTestNode struct {
	chainTestNodeArguments []string
	chainTestNodeEnv       []string
	chainTestNodeLog       string
	chainTestNodeURL       string
	chainTestNodeCommand   *exec.Cmd
}

// chainTestPortFree returns a TCP port of 127.0.0.1 that nothing listens on.
func chainTestPortFree(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// chainTestNodeStart starts cx chain node with arguments and the extra
// environment env, logging to log, and waits for its HTTP API.
func chainTestNodeStart(t *testing.T, node *chainTestNode) {
	t.Helper()
	logFile, err := os.OpenFile(node.chainTestNodeLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], append([]string{"chain", "node"}, node.chainTestNodeArguments...)...)
	command.Env = append(append(os.Environ(), "CX_TEST_RUN_MAIN=1"), node.chainTestNodeEnv...)
	command.Stdout, command.Stderr = logFile, logFile
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if err := logFile.Close(); err != nil {
		t.Fatal(err)
	}
	node.chainTestNodeCommand = command
	t.Cleanup(func() { chainTestNodeStop(t, node) })
	deadline := time.Now().Add(time.Minute)
	for {
		if _, err := chainNodeClient.Get(node.chainTestNodeURL + "/cx/state"); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node of %s does not answer, its log:\n%s", node.chainTestNodeLog, chainTestNodeLogRead(node))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// chainTestNodeStop interrupts the node and waits for it to end.
func chainTestNodeStop(t *testing.T, node *chainTestNode) {
	command := node.chainTestNodeCommand
	if command == nil {
		return
	}
	node.chainTestNodeCommand = nil
	command.Process.Signal(os.Interrupt) //nolint:errcheck,gosec // a node that ended already is fine
	ended := make(chan error, 1)
	go func() { ended <- command.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the node of %s ended with %v", node.chainTestNodeLog, err)
		}
	case <-time.After(30 * time.Second):
		command.Process.Kill() //nolint:errcheck,gosec // the node of this test only
		t.Errorf("the node of %s did not stop on an interrupt: %v", node.chainTestNodeLog, <-ended)
		return
	}
}

// chainTestNodeLogRead returns the log of node.
func chainTestNodeLogRead(node *chainTestNode) string {
	content, err := os.ReadFile(node.chainTestNodeLog)
	if err != nil {
		return err.Error()
	}
	return string(content)
}

// chainTestCx runs cx with arguments as the tests run main and returns the
// key value lines it prints.
func chainTestCx(t *testing.T, arguments ...string) map[string]string {
	t.Helper()
	command := exec.Command(os.Args[0], arguments...)
	command.Env = append(os.Environ(), "CX_TEST_RUN_MAIN=1")
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("cx %s: %v\n%s%s", strings.Join(arguments, " "), err, stdout.String(), stderr.String())
	}
	values := map[string]string{}
	for _, line := range strings.Split(stdout.String(), "\n") {
		key, value, _ := strings.Cut(line, " ")
		values[key] = value
	}
	return values
}

// chainTestNodeValues returns the key value lines of section of the answer
// of node to a GET of path, nil when the node answers 404.
func chainTestNodeValues(t *testing.T, node *chainTestNode, path, section string) map[string]string {
	t.Helper()
	content, err := chainNodeGet(node.chainTestNodeURL, path)
	if err == errChainNodeNotFound {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	values, problem := chainNodeSectionValues(content, section)
	if problem != "" {
		t.Fatal(problem)
	}
	return values
}

// chainTestNodesSynced waits until the peer is at the head of the publisher,
// at least at sequence, and returns the state hash of both.
func chainTestNodesSynced(t *testing.T, publisher, peer *chainTestNode, sequence uint64) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		a := chainTestNodeValues(t, publisher, "/cx/state", chainNodeSectionState)
		b := chainTestNodeValues(t, peer, "/cx/state", chainNodeSectionState)
		reached, err := strconv.ParseUint(a["sequence"], 10, 64)
		if err == nil && reached >= sequence && a["sequence"] == b["sequence"] && a["block"] == b["block"] {
			if a["state_hash"] != b["state_hash"] {
				t.Fatalf("at block %s the publisher has %s and the peer %s", a["sequence"], a["state_hash"], b["state_hash"])
			}
			return a["state_hash"]
		}
		if time.Now().After(deadline) {
			t.Fatalf("the peer is at block %s, the publisher at %s, the peer log:\n%s", b["sequence"], a["sequence"], chainTestNodeLogRead(peer))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// chainTestNodes is a publisher and a peer of one fiber chain run as child
// processes, and the files of the chain.
type chainTestNodes struct {
	chainTestNodesDirectory string
	chainTestNodesSecret    string
	chainTestNodesPublisher *chainTestNode
	chainTestNodesPeer      *chainTestNode
}

// chainTestNodesStart writes a key, a fiber file and spec for the chain
// example name and starts a publisher and a peer of it. With tamper the
// publisher writes wrong receipts.
func chainTestNodesStart(t *testing.T, spec chain.Spec, name string, tamper bool) *chainTestNodes {
	t.Helper()
	directory := t.TempDir()
	nodes := &chainTestNodes{chainTestNodesDirectory: directory, chainTestNodesSecret: filepath.Join(directory, "secret.hex")}
	_, secretKey := cipher.GenerateKeyPair()
	specPath, fiberPath := filepath.Join(directory, "spec.txt"), filepath.Join(directory, "fiber.txt")
	if err := os.WriteFile(nodes.chainTestNodesSecret, []byte(secretKey.Hex()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(specPath, chain.SpecWrite(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	chainTestCx(t, "chain", "fiber", "--secret-key", nodes.chainTestNodesSecret, "-o", fiberPath)
	source, err := filepath.Abs(filepath.Join(chainTestExamples, name))
	if err != nil {
		t.Fatal(err)
	}
	publisherPort, publisherHTTP, peerPort, peerHTTP := chainTestPortFree(t), chainTestPortFree(t), chainTestPortFree(t), chainTestPortFree(t)
	common := []string{"--spec", specPath, "--fiber", fiberPath}
	nodes.chainTestNodesPublisher = &chainTestNode{
		chainTestNodeArguments: append(append([]string{}, common...), "--data-dir", filepath.Join(directory, "a"), "--port", publisherPort, "--http", publisherHTTP, "--secret-key", nodes.chainTestNodesSecret, "--block-interval", "1", source),
		chainTestNodeLog:       filepath.Join(directory, "a.log"),
		chainTestNodeURL:       "http://127.0.0.1:" + publisherHTTP,
	}
	if tamper {
		nodes.chainTestNodesPublisher.chainTestNodeEnv = []string{chainTestNodeTamperEnv + "=1"}
	}
	nodes.chainTestNodesPeer = &chainTestNode{
		chainTestNodeArguments: append(append([]string{}, common...), "--data-dir", filepath.Join(directory, "b"), "--port", peerPort, "--http", peerHTTP, "--peer", "127.0.0.1:"+publisherPort, source),
		chainTestNodeLog:       filepath.Join(directory, "b.log"),
		chainTestNodeURL:       "http://127.0.0.1:" + peerHTTP,
	}
	chainTestNodeStart(t, nodes.chainTestNodesPublisher)
	chainTestNodeStart(t, nodes.chainTestNodesPeer)
	deadline := time.Now().Add(time.Minute)
	for chainTestNodeValues(t, nodes.chainTestNodesPublisher, "/cx/state", chainNodeSectionState)["started"] != "true" {
		if time.Now().After(deadline) {
			t.Fatalf("the genesis entry is in no block, the publisher log:\n%s", chainTestNodeLogRead(nodes.chainTestNodesPublisher))
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nodes
}

// chainTestNodesCalls splits the funds of the publisher key and sends the
// calls of texts at once, so several share a block, then waits for each.
// It returns the highest block sequence of the calls.
func chainTestNodesCalls(t *testing.T, nodes *chainTestNodes, texts []string) uint64 {
	t.Helper()
	publisher := nodes.chainTestNodesPublisher.chainTestNodeURL
	if len(texts) > 1 {
		chainTestCx(t, "chain", "split", "--node", publisher, "--secret-key", nodes.chainTestNodesSecret, "--count", strconv.Itoa(len(texts)-1), "--wait")
	}
	var transactions []string
	for _, text := range texts {
		call, problem := chain.CallParse(text)
		if problem != nil {
			t.Fatal(problem.RefusalMessage)
		}
		arguments := append([]string{"chain", "call", "--node", publisher, "--secret-key", nodes.chainTestNodesSecret, "--call", call.CallFunction}, call.CallArguments...)
		transactions = append(transactions, chainTestCx(t, arguments...)["transaction"])
	}
	var highest uint64
	for _, transaction := range transactions {
		if sequence := chainTestNodeTransactionWait(t, nodes.chainTestNodesPublisher, transaction); sequence > highest {
			highest = sequence
		}
	}
	return highest
}

// chainTestNodeTransactionWait waits for the block of transaction on node and
// returns its sequence.
func chainTestNodeTransactionWait(t *testing.T, node *chainTestNode, transaction string) uint64 {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		if values := chainTestNodeValues(t, node, "/cx/transaction?transaction="+transaction, chainNodeSectionTransaction); values != nil {
			sequence, err := strconv.ParseUint(values["sequence"], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return sequence
		}
		if time.Now().After(deadline) {
			t.Fatalf("transaction %s is in no block, the log:\n%s", transaction, chainTestNodeLogRead(node))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// chainTestNodeCalls returns the calls of the chain of node in order, each
// as its fields: sequence, transaction, steps, refusal code, state hash and
// the call text.
func chainTestNodeCalls(t *testing.T, node *chainTestNode) ([][]string, string) {
	t.Helper()
	content, err := chainNodeGet(node.chainTestNodeURL, "/cx/calls")
	if err != nil {
		t.Fatal(err)
	}
	sections, err := textsections.TextSectionsRead(content)
	if err != nil {
		t.Fatal(err)
	}
	section, _ := textsections.TextSectionFind(sections, chainNodeSectionCalls)
	var calls [][]string
	for _, entry := range section.TextSectionEntries {
		fields := strings.SplitN(entry.TextSectionEntryText, " ", 6)
		if len(fields) != 6 {
			t.Fatalf("a calls line %q", entry.TextSectionEntryText)
		}
		calls = append(calls, fields)
	}
	return calls, string(content)
}

// chainTestNodesCheck waits until the peer reaches the head of the
// publisher at sequence or later, checks that both list the same calls,
// and that the state hash is the one cx chain publish reaches with the
// calls that ran, in block order. It returns the calls.
func chainTestNodesCheck(t *testing.T, nodes *chainTestNodes, name string, sequence uint64) [][]string {
	t.Helper()
	hash := chainTestNodesSynced(t, nodes.chainTestNodesPublisher, nodes.chainTestNodesPeer, sequence)
	calls, published := chainTestNodeCalls(t, nodes.chainTestNodesPublisher)
	_, checked := chainTestNodeCalls(t, nodes.chainTestNodesPeer)
	if published != checked {
		t.Fatalf("the publisher lists the calls\n%s\nthe peer\n%s", published, checked)
	}
	var ran []string
	for _, call := range calls {
		if call[3] == "0" {
			ran = append(ran, call[5])
		}
	}
	if want := chainTestPublishReference(t, nodes, name, ran); hash != want {
		t.Fatalf("both nodes reach %s, cx chain publish of the calls that ran %s", hash, want)
	}
	t.Logf("%s: block %d, %d calls, publisher and peer at %s", name, sequence, len(calls), hash)
	return calls
}

// chainTestNodesSkip skips the tests that run nodes as child processes in
// -short and off Linux, the one host they were checked on.
func chainTestNodesSkip(t *testing.T) {
	t.Helper()
	if testing.Short() || runtime.GOOS != "linux" {
		t.Skip("runs cx chain node processes, linux without -short only")
	}
}

// TestChainFiberNodesExamples runs counter, contract, slices and genetic on a
// publisher and a peer process. The calls of each example go in at once.
func TestChainFiberNodesExamples(t *testing.T) {
	chainTestNodesSkip(t)
	spec := chainSpecDefault()
	for _, name := range []string{"counter.cx", "contract.cx", "slices.cx", "genetic.cx"} {
		t.Run(name, func(t *testing.T) {
			nodes := chainTestNodesStart(t, spec, name, false)
			var texts []string
			for _, call := range chainTestCalls(t, name) {
				texts = append(texts, chain.CallText(call))
			}
			sequence := chainTestNodesCalls(t, nodes, texts)
			if calls := chainTestNodesCheck(t, nodes, name, sequence); len(calls) != len(texts) {
				t.Fatalf("the chain has %d calls, want %d", len(calls), len(texts))
			}
		})
	}
}

// TestChainFiberNodesRefused sends calls that fault, reach step_limit or name
// no function. Each is in a block, burns coin hours and leaves the state
// unchanged on both nodes. The peer then restarts on its database, and
// again on an empty one, and reaches the same hash.
func TestChainFiberNodesRefused(t *testing.T) {
	chainTestNodesSkip(t)
	spec := chainSpecDefault()
	spec.SpecStepLimit = 100_000
	nodes := chainTestNodesStart(t, spec, "fault.cx", false)
	sequence := chainTestNodesCalls(t, nodes, []string{"bc.divide 5", "bc.divide 0", "bc.spin", "bc.missing", "bc.divide 4"})
	calls := chainTestNodesCheck(t, nodes, "fault.cx", sequence)
	codes := map[string]string{`bc.divide "5"`: "0", `bc.divide "0"`: "2004", "bc.spin": "2007", "bc.missing": "2003", `bc.divide "4"`: "0"}
	for _, call := range calls {
		if call[3] != codes[call[5]] {
			t.Errorf("%s: refusal code %s, want %s", call[5], call[3], codes[call[5]])
		}
		for _, node := range []*chainTestNode{nodes.chainTestNodesPublisher, nodes.chainTestNodesPeer} {
			burned := chainTestNodeValues(t, node, "/cx/transaction?transaction="+call[1], chainNodeSectionTransaction)["burned_hours"]
			if hours, err := strconv.ParseUint(burned, 10, 64); err != nil || hours == 0 {
				t.Errorf("%s burned %q coin hours on %s", call[5], burned, node.chainTestNodeLog)
			}
		}
	}
	peer := nodes.chainTestNodesPeer
	chainTestNodeStop(t, peer)
	sequence = chainTestNodesCalls(t, nodes, []string{"bc.divide 2", "bc.divide 0"})
	chainTestNodeStart(t, peer)
	chainTestNodesCheck(t, nodes, "fault.cx", sequence)
	chainTestNodeStop(t, peer)
	if err := os.RemoveAll(filepath.Join(nodes.chainTestNodesDirectory, "b")); err != nil {
		t.Fatal(err)
	}
	chainTestNodeStart(t, peer)
	chainTestNodesCheck(t, nodes, "fault.cx", sequence)
}

// TestChainFiberNodesTampered runs a publisher that writes a wrong state hash
// into the receipt. The peer refuses that block and stays at the one before.
func TestChainFiberNodesTampered(t *testing.T) {
	chainTestNodesSkip(t)
	nodes := chainTestNodesStart(t, chainSpecDefault(), "counter.cx", true)
	before := chainTestNodesSynced(t, nodes.chainTestNodesPublisher, nodes.chainTestNodesPeer, 1)
	transaction := chainTestCx(t, "chain", "call", "--node", nodes.chainTestNodesPublisher.chainTestNodeURL, "--secret-key", nodes.chainTestNodesSecret, "--call", "bc.incCounter")["transaction"]
	sequence := chainTestNodeTransactionWait(t, nodes.chainTestNodesPublisher, transaction)
	deadline := time.Now().Add(time.Minute)
	for !strings.Contains(chainTestNodeLogRead(nodes.chainTestNodesPeer), fmt.Sprintf("block %d refused: the receipt says", sequence)) {
		if time.Now().After(deadline) {
			t.Fatalf("the peer did not refuse block %d, its log:\n%s", sequence, chainTestNodeLogRead(nodes.chainTestNodesPeer))
		}
		time.Sleep(200 * time.Millisecond)
	}
	state := chainTestNodeValues(t, nodes.chainTestNodesPeer, "/cx/state", chainNodeSectionState)
	if state["sequence"] != strconv.FormatUint(sequence-1, 10) || state["state_hash"] != before {
		t.Fatalf("the peer is at block %s with %s, want block %d with %s", state["sequence"], state["state_hash"], sequence-1, before)
	}
	t.Logf("the peer refused block %d and stays at %s", sequence, before)
}

// chainTestPublishReference returns the last state hash cx chain publish
// prints for the calls of texts on the chain example name, run in a process
// of its own from the examples directory, so it compiles the file under its
// base name as the nodes do.
func chainTestPublishReference(t *testing.T, nodes *chainTestNodes, name string, texts []string) string {
	t.Helper()
	callsPath := filepath.Join(nodes.chainTestNodesDirectory, "reference.calls")
	if err := os.WriteFile(callsPath, []byte(strings.Join(texts, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	examples, err := filepath.Abs(chainTestExamples)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "chain", "publish", "--spec", filepath.Join(nodes.chainTestNodesDirectory, "spec.txt"), "--calls", callsPath,
		"--secret-key", nodes.chainTestNodesSecret, "-o", filepath.Join(nodes.chainTestNodesDirectory, "reference.cxlog"), name)
	command.Dir = examples
	command.Env = append(os.Environ(), "CX_TEST_RUN_MAIN=1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("cx chain publish: %v\n%s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) != 3 {
		t.Fatalf("cx chain publish ends with %q", lines[len(lines)-1])
	}
	return fields[2]
}

// TestChainSourceBaseNames gives cx chain genesis and the program hash of a
// node the same source in two directories and under another base name. The
// directory changes neither, and the base name changes both (#671).
func TestChainSourceBaseNames(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(chainTestExamples, "counter.cx"))
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	specPath := filepath.Join(directory, "spec.txt")
	if err := os.WriteFile(specPath, chain.SpecWrite(chainSpecDefault()), 0o600); err != nil {
		t.Fatal(err)
	}
	var states [][]byte
	var hashes [][sha256.Size]byte
	for _, path := range []string{"a/counter.cx", "b/counter.cx", "a/tally.cx"} {
		path = filepath.Join(directory, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, source, 0o600); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(directory, fmt.Sprintf("%d.cxstate", len(states)))
		chainTestCx(t, "chain", "genesis", "--spec", specPath, "-o", statePath, path)
		state, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := chainProgramHash([]string{path})
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, state)
		hashes = append(hashes, hash)
	}
	if !bytes.Equal(states[0], states[1]) || hashes[0] != hashes[1] {
		t.Errorf("the same source in two directories gives different states or program hashes")
	}
	if bytes.Equal(states[0], states[2]) || hashes[0] == hashes[2] {
		t.Errorf("another base name gives the same state or program hash")
	}
}
