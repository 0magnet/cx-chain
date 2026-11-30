//go:build !js && !wasip1 && !tinygo

package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/skycoin/skycoin/src/cipher"
	"github.com/skycoin/skycoin/src/coin"
	"github.com/skycoin/skycoin/src/daemon"
	"github.com/skycoin/skycoin/src/params"
	"github.com/skycoin/skycoin/src/util/useragent"
	"github.com/skycoin/skycoin/src/visor"

	textsections "github.com/skycoin/skycoin-cx/t0-cx-core-textsections"
	"github.com/skycoin/skycoin-cx/t0-cx-core-valuetypes"
	"github.com/skycoin/skycoin-cx/t4-cx-compiler-astbuild"
	chain "github.com/skycoin/skycoin-cx/t5-cx-runtime-chain"
	fiberchain "github.com/skycoin/skycoin-cx/t6-cx-runtime-fiberchain"
)

// chainNodeAdjust, when set, changes the visor config of cx chain node
// before the node starts. Only the tests set it.
var chainNodeAdjust func(config *visor.Config, ledger *fiberchain.Ledger)

// chainNodeCoinsDefault is the coins of the genesis block cx chain fiber
// writes, 100 million coins in droplets as on Skycoin.
const chainNodeCoinsDefault uint64 = 100_000_000 * 1_000_000

// chainNodeBlockIntervalDefault is the seconds between the blocks of the
// publisher without --block-interval.
const chainNodeBlockIntervalDefault = 2

// chainNodeWaitLimit is how long cx chain call --wait waits for its block.
const chainNodeWaitLimit = 2 * time.Minute

// chainNodeBlocksBatch is how many stored blocks a node checks at a time
// when it starts.
const chainNodeBlocksBatch = 100

// Sections of the fiber file and of the answers of the HTTP API of a node.
const (
	chainNodeSectionFiber       = "fiber"
	chainNodeSectionState       = "state"
	chainNodeSectionCall        = "call"
	chainNodeSectionCalls       = "calls"
	chainNodeSectionOutputs     = "outputs"
	chainNodeSectionTransaction = "transaction"
)

// chainFiber holds the parameters of a fiber chain that every node of it
// shares: the publisher public key and the genesis block.
type chainFiber struct {
	chainFiberPublicKey        cipher.PubKey
	chainFiberGenesisAddress   cipher.Address
	chainFiberGenesisTimestamp uint64
	chainFiberGenesisCoins     uint64
	chainFiberGenesisSignature cipher.Sig
}

// chainNodeCommandRun runs the cx chain commands of a node on a fiber
// chain, see docs/ChainOnSkycoin.md.
func chainNodeCommandRun(command string, options chainOptions) int {
	switch command {
	case "fiber":
		return chainFiberWriteRun(options)
	case "node":
		return chainNodeRun(options)
	case "call":
		return chainNodeCallRun(options)
	case "split":
		return chainNodeSplitRun(options)
	}
	return chainNodeStateRun(options)
}

// chainFiberWriteRun writes the fiber file of a new chain with the key of
// --secret-key as publisher.
func chainFiberWriteRun(options chainOptions) int {
	secretKey, problem := chainSecretKeyRead(options.chainOptionsSecretKey)
	if problem != "" {
		return chainFail(problem)
	}
	address := cipher.MustAddressFromSecKey(secretKey)
	timestamp := uint64(time.Now().Unix()) //nolint:gosec // the clock is after 1970
	genesis, err := coin.NewGenesisBlock(address, chainNodeCoinsDefault, timestamp)
	if err != nil {
		return chainFail(err.Error())
	}
	signature, err := cipher.SignHash(genesis.HashHeader(), secretKey)
	if err != nil {
		return chainFail(err.Error())
	}
	content := chainNodeSectionWrite("CX chain on a Skycoin fiber chain, see docs/ChainOnSkycoin.md", chainNodeSectionFiber, [][2]string{
		{"public_key", cipher.MustPubKeyFromSecKey(secretKey).Hex()},
		{"genesis_address", address.String()},
		{"genesis_timestamp", strconv.FormatUint(timestamp, 10)},
		{"genesis_coins", strconv.FormatUint(chainNodeCoinsDefault, 10)},
		{"genesis_signature", signature.Hex()},
	})
	output := options.chainOptionsOutput
	if output == "" {
		output = "fiber.txt"
	}
	if err := os.WriteFile(output, content, 0o644); err != nil { //nolint:gosec // the fiber file is public
		return chainFail(err.Error())
	}
	return valuetypes.CXSuccess
}

// chainFiberRead reads the fiber file at path.
func chainFiberRead(path string) (chainFiber, string) {
	var fiber chainFiber
	content, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return fiber, err.Error()
	}
	values, problem := chainNodeSectionValues(content, chainNodeSectionFiber)
	if problem != "" {
		return fiber, path + ": " + problem
	}
	if fiber.chainFiberPublicKey, err = cipher.PubKeyFromHex(values["public_key"]); err != nil {
		return fiber, path + ": public_key: " + err.Error()
	}
	if fiber.chainFiberGenesisAddress, err = cipher.DecodeBase58Address(values["genesis_address"]); err != nil {
		return fiber, path + ": genesis_address: " + err.Error()
	}
	if fiber.chainFiberGenesisTimestamp, err = strconv.ParseUint(values["genesis_timestamp"], 10, 64); err != nil {
		return fiber, path + ": genesis_timestamp: " + err.Error()
	}
	if fiber.chainFiberGenesisCoins, err = strconv.ParseUint(values["genesis_coins"], 10, 64); err != nil {
		return fiber, path + ": genesis_coins: " + err.Error()
	}
	if fiber.chainFiberGenesisSignature, err = cipher.SigFromHex(values["genesis_signature"]); err != nil {
		return fiber, path + ": genesis_signature: " + err.Error()
	}
	return fiber, ""
}

// chainSecretKeyRead reads a secret key in hex from the file at path.
func chainSecretKeyRead(path string) (cipher.SecKey, string) {
	if path == "" {
		return cipher.SecKey{}, "--secret-key is missing"
	}
	text, err := os.ReadFile(path) //nolint:gosec // the operator names the file
	if err != nil {
		return cipher.SecKey{}, err.Error()
	}
	secretKey, err := cipher.SecKeyFromHex(strings.TrimSpace(string(text)))
	if err != nil {
		return cipher.SecKey{}, "--secret-key: " + err.Error()
	}
	return secretKey, ""
}

// chainNodeRun runs a node of the fiber chain of --fiber until it gets an
// interrupt. With --secret-key it publishes the blocks.
func chainNodeRun(options chainOptions) int {
	if options.chainOptionsFiber == "" || options.chainOptionsDirectory == "" || options.chainOptionsPort == "" || options.chainOptionsHTTP == "" {
		return chainFail("node needs --spec, --fiber, --data-dir, --port and --http")
	}
	spec, problem := chainSpecLoad(options)
	if problem != "" {
		return chainFail(problem)
	}
	specText, err := os.ReadFile(options.chainOptionsSpec)
	if err != nil {
		return chainFail(err.Error())
	}
	fiber, problem := chainFiberRead(options.chainOptionsFiber)
	if problem != "" {
		return chainFail(problem)
	}
	var secretKey cipher.SecKey
	if options.chainOptionsSecretKey != "" {
		if secretKey, problem = chainSecretKeyRead(options.chainOptionsSecretKey); problem != "" {
			return chainFail(problem)
		}
		if cipher.MustPubKeyFromSecKey(secretKey) != fiber.chainFiberPublicKey {
			return chainFail("--secret-key is not the key of the publisher of --fiber")
		}
	}
	port, err := strconv.Atoi(options.chainOptionsPort)
	if err != nil {
		return chainFail("--port: " + err.Error())
	}
	interval := uint64(chainNodeBlockIntervalDefault)
	if options.chainOptionsBlockInterval != "" {
		if interval, err = strconv.ParseUint(options.chainOptionsBlockInterval, 10, 64); err != nil || interval == 0 {
			return chainFail("--block-interval wants a number of seconds above 0")
		}
	}
	var names []string
	var sources [][]byte
	for _, name := range options.chainOptionsRest {
		source, err := os.ReadFile(name) //nolint:gosec // the operator names the sources
		if err != nil {
			return chainFail(err.Error())
		}
		names = append(names, filepath.Base(name))
		sources = append(sources, source)
	}
	if code := chainNodeCompile(options.chainOptionsRest); code != valuetypes.CXSuccess {
		return code
	}
	genesis, chainProblem := chain.StepGenesis(astbuild.AST, spec)
	if chainProblem != nil {
		return chainFail(chainProblem.RefusalMessage)
	}
	ledger, err := fiberchain.LedgerNew(fiberchain.LedgerConfig{
		LedgerConfigSpec:         spec,
		LedgerConfigSpecText:     specText,
		LedgerConfigProgramHash:  fiberchain.ProgramHash(names, sources),
		LedgerConfigGenesis:      genesis,
		LedgerConfigBurnFactor:   params.UserVerifyTxn.BurnFactor,
		LedgerConfigBlockSizeMax: params.UserVerifyTxn.MaxTransactionSize,
		LedgerConfigPublisherKey: secretKey,
	})
	if err != nil {
		return chainFail(err.Error())
	}
	if err := chainNodeServe(options, fiber, secretKey, ledger, port, interval); err != nil {
		return chainFail(err.Error())
	}
	return valuetypes.CXSuccess
}

// chainNodeCompile compiles sources as chainCompile does, but names each file
// by its base name, which the compiled program stores. Nodes given other
// paths to the same files then compile the same program.
func chainNodeCompile(sources []string) int {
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

// chainNodeServe opens the database of the node, checks the blocks it
// holds and runs the node until it gets an interrupt.
func chainNodeServe(options chainOptions, fiber chainFiber, secretKey cipher.SecKey, ledger *fiberchain.Ledger, port int, interval uint64) error {
	publisher := secretKey != cipher.SecKey{}
	visorConfig := visor.NewConfig()
	visorConfig.BlockPublisher = publisher
	visorConfig.Arbitrating = publisher
	visorConfig.BlockchainPubkey = fiber.chainFiberPublicKey
	visorConfig.BlockchainSeckey = secretKey
	visorConfig.Distribution = params.MainNetDistribution
	visorConfig.GenesisAddress = fiber.chainFiberGenesisAddress
	visorConfig.GenesisSignature = fiber.chainFiberGenesisSignature
	visorConfig.GenesisTimestamp = fiber.chainFiberGenesisTimestamp
	visorConfig.GenesisCoinVolume = fiber.chainFiberGenesisCoins
	visorConfig.BlockCheck = ledger.BlockCheck
	visorConfig.BlockBodyFinish = ledger.BlockBodyFinish
	if chainNodeAdjust != nil {
		chainNodeAdjust(&visorConfig, ledger)
	}
	if err := os.MkdirAll(options.chainOptionsDirectory, 0o700); err != nil {
		return err
	}
	db, err := visor.OpenDB(filepath.Join(options.chainOptionsDirectory, "data.db"), false)
	if err != nil {
		return err
	}
	defer db.Close() //nolint:errcheck // closed on the way out
	node, err := visor.New(visorConfig, db, nil)
	if err != nil {
		return err
	}
	genesisBlock, err := coin.NewGenesisBlock(fiber.chainFiberGenesisAddress, fiber.chainFiberGenesisCoins, fiber.chainFiberGenesisTimestamp)
	if err != nil {
		return err
	}
	daemonConfig := chainNodeDaemonConfig(options, fiber, port, interval)
	daemonConfig.Daemon.GenesisHash = genesisBlock.HashHeader()
	daemonNode, err := daemon.New(daemonConfig, node)
	if err != nil {
		return err
	}
	if err := node.Init(); err != nil {
		return err
	}
	if err := chainNodeBlocksCheck(node, ledger); err != nil {
		return err
	}
	if publisher {
		if err := chainNodeGenesisEntrySend(node, daemonNode, ledger); err != nil {
			return err
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+options.chainOptionsHTTP)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: chainNodeServeMux(node, daemonNode, ledger, publisher), ReadHeaderTimeout: 10 * time.Second}
	go server.Serve(listener) //nolint:errcheck // Close ends it
	defer server.Close()      //nolint:errcheck // closed on the way out
	stopped := make(chan error, 1)
	go func() { stopped <- daemonNode.Run() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case <-signals:
	case err := <-stopped:
		return err
	}
	daemonNode.Shutdown()
	return <-stopped
}

// chainNodeDaemonConfig returns the daemon config of a node on 127.0.0.1
// with --port that connects to --peer.
func chainNodeDaemonConfig(options chainOptions, fiber chainFiber, port int, interval uint64) daemon.Config {
	var peers []string
	if options.chainOptionsPeer != "" {
		peers = strings.Split(options.chainOptionsPeer, ",")
	}
	config := daemon.NewConfig()
	config.Pool.DefaultConnections = peers
	config.Pex.DataDirectory = options.chainOptionsDirectory
	config.Pex.Disabled = true
	config.Pex.AllowLocalhost = true
	config.Pex.DownloadPeerList = false
	config.Pex.DefaultConnections = peers
	config.Daemon.Address = "127.0.0.1"
	config.Daemon.Port = port
	config.Daemon.LocalhostOnly = true
	config.Daemon.DataDirectory = options.chainOptionsDirectory
	config.Daemon.DefaultConnections = peers
	config.Daemon.DisableOutgoingConnections = len(peers) == 0
	config.Daemon.BlockchainPubkey = fiber.chainFiberPublicKey
	config.Daemon.UserAgent = useragent.Data{Coin: "cxchain", Version: "0.1.0"}
	config.Daemon.BlockCreationInterval = interval
	config.Daemon.BlocksRequestRate = time.Second
	config.Daemon.BlocksAnnounceRate = time.Second
	config.Daemon.OutgoingRate = time.Second
	config.Daemon.LogPings = false
	return config
}

// chainNodeBlocksCheck checks every block the database of node holds, from
// genesis, as a node that starts again trusts none of them.
func chainNodeBlocksCheck(node *visor.Visor, ledger *fiberchain.Ledger) error {
	head, found, err := node.HeadBkSeq()
	if err != nil || !found {
		return err
	}
	for start := uint64(0); start <= head; start += chainNodeBlocksBatch {
		blocks, err := node.GetBlocksInRange(start, min(start+chainNodeBlocksBatch-1, head))
		if err != nil {
			return err
		}
		for _, block := range blocks {
			if err := ledger.BlockCheck(block); err != nil {
				return err
			}
		}
	}
	return nil
}

// chainNodeGenesisEntrySend sends the genesis entry when the chain does not
// hold it yet and it is not waiting in the unconfirmed pool.
func chainNodeGenesisEntrySend(node *visor.Visor, daemonNode *daemon.Daemon, ledger *fiberchain.Ledger) error {
	head, err := chainNodeHead(node)
	if err != nil {
		return err
	}
	block, found := ledger.BlockFind(head.HashHeader())
	if !found {
		return errors.New("the head block is not checked")
	}
	if block.LedgerBlockStarted {
		return nil
	}
	pending, err := node.GetAllUnconfirmedTransactions()
	if err != nil {
		return err
	}
	for _, unconfirmed := range pending {
		for _, input := range unconfirmed.Transaction.In {
			if input == block.LedgerBlockGenesisOutput {
				return nil
			}
		}
	}
	genesisBlock, err := node.GetSignedBlockBySeq(0)
	if err != nil {
		return err
	}
	txn, err := ledger.GenesisEntryMake(*genesisBlock, head.Time())
	if err != nil {
		return err
	}
	return daemonNode.InjectTransaction(txn)
}

// chainNodeHead returns the head block of node.
func chainNodeHead(node *visor.Visor) (*coin.SignedBlock, error) {
	sequence, found, err := node.HeadBkSeq()
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("the chain has no genesis block")
	}
	return node.GetSignedBlockBySeq(sequence)
}

// chainNodeServeMux returns the HTTP API of a node, in the CX text form:
// the state, one call, the calls of every block, the outputs of an address,
// and a POST of a transaction.
func chainNodeServeMux(node *visor.Visor, daemonNode *daemon.Daemon, ledger *fiberchain.Ledger, publisher bool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/cx/state", func(writer http.ResponseWriter, _ *http.Request) {
		head, block, err := chainNodeHeadBlock(node, ledger)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusServiceUnavailable)
			return
		}
		writer.Write(chainNodeSectionWrite("", chainNodeSectionState, [][2]string{ //nolint:errcheck,gosec // a failed write ends the answer
			{"sequence", strconv.FormatUint(head.Seq(), 10)},
			{"block", head.HashHeader().Hex()},
			{"started", strconv.FormatBool(block.LedgerBlockStarted)},
			{"state_hash", hex.EncodeToString(block.LedgerBlockStateHash[:])},
			{"publisher", strconv.FormatBool(publisher)},
			{"burn_factor", strconv.FormatUint(uint64(params.UserVerifyTxn.BurnFactor), 10)},
		}))
	})
	mux.HandleFunc("/cx/call", func(writer http.ResponseWriter, request *http.Request) {
		transaction, err := cipher.SHA256FromHex(request.URL.Query().Get("transaction"))
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		block, index, found := ledger.CallFind(transaction)
		if found {
			stored, err := node.GetSignedBlockBySeq(block.LedgerBlockSequence)
			found = err == nil && stored != nil && stored.HashHeader() == block.LedgerBlockHash
		}
		if !found {
			http.Error(writer, "the call is in no block yet", http.StatusNotFound)
			return
		}
		call := block.LedgerBlockCalls[index]
		writer.Write(chainNodeSectionWrite("", chainNodeSectionCall, [][2]string{ //nolint:errcheck,gosec // a failed write ends the answer
			{"steps", strconv.FormatUint(call.LedgerCallResult.CallResultStepCount, 10)},
			{"refusal_code", strconv.FormatUint(uint64(call.LedgerCallResult.CallResultRefusalCode), 10)},
			{"state_hash", hex.EncodeToString(block.LedgerBlockStateHash[:])},
			{"message", strings.ReplaceAll(call.LedgerCallMessage, "\n", " ")},
		}))
	})
	mux.HandleFunc("/cx/calls", func(writer http.ResponseWriter, _ *http.Request) {
		content, err := chainNodeCallsWrite(node, ledger)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusServiceUnavailable)
			return
		}
		writer.Write(content) //nolint:errcheck,gosec // a failed write ends the answer
	})
	mux.HandleFunc("/cx/outputs", func(writer http.ResponseWriter, request *http.Request) {
		content, err := chainNodeOutputsWrite(node, request.URL.Query().Get("address"))
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		writer.Write(content) //nolint:errcheck,gosec // a failed write ends the answer
	})
	mux.HandleFunc("/cx/transaction", func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			chainNodeTransactionWrite(writer, node, request.URL.Query().Get("transaction"))
			return
		}
		body, err := io.ReadAll(io.LimitReader(request.Body, 1<<20))
		var txn coin.Transaction
		if err == nil {
			txn, err = coin.DeserializeTransactionHex(strings.TrimSpace(string(body)))
		}
		if err == nil && publisher {
			err = daemonNode.InjectTransaction(txn)
		} else if err == nil {
			err = daemonNode.InjectBroadcastTransaction(txn)
		}
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		fmt.Fprintf(writer, "transaction %s\n", txn.Hash().Hex()) //nolint:errcheck,gosec // a failed write ends the answer
	})
	return mux
}

// chainNodeTransactionWrite answers the block sequence of the transaction
// with hash text and the coin hours it burned, 404 while it is in no block.
func chainNodeTransactionWrite(writer http.ResponseWriter, node *visor.Visor, text string) {
	hash, err := cipher.SHA256FromHex(text)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	txn, inputs, err := node.GetTransactionWithInputs(hash)
	if err != nil || txn == nil || !txn.Status.Confirmed {
		http.Error(writer, "the transaction is in no block", http.StatusNotFound)
		return
	}
	var burned uint64
	for _, input := range inputs {
		burned += input.CalculatedHours
	}
	if kept, err := txn.Transaction.OutputHours(); err == nil {
		burned -= kept
	}
	writer.Write(chainNodeSectionWrite("", chainNodeSectionTransaction, [][2]string{ //nolint:errcheck,gosec // a failed write ends the answer
		{"sequence", strconv.FormatUint(txn.Status.BlockSeq, 10)},
		{"burned_hours", strconv.FormatUint(burned, 10)},
	}))
}

// chainNodeHeadBlock returns the head block of node and its CX side.
func chainNodeHeadBlock(node *visor.Visor, ledger *fiberchain.Ledger) (*coin.SignedBlock, fiberchain.LedgerBlock, error) {
	head, err := chainNodeHead(node)
	if err != nil {
		return nil, fiberchain.LedgerBlock{}, err
	}
	block, found := ledger.BlockFind(head.HashHeader())
	if !found {
		return nil, block, errors.New("the head block is not checked")
	}
	return head, block, nil
}

// chainNodeCallsWrite returns every call of the chain of node, one per
// line: the block sequence, the transaction, the steps, the refusal code,
// the state hash after the block and the call.
func chainNodeCallsWrite(node *visor.Visor, ledger *fiberchain.Ledger) ([]byte, error) {
	head, err := chainNodeHead(node)
	if err != nil {
		return nil, err
	}
	section := textsections.TextSection{TextSectionName: chainNodeSectionCalls, TextSectionColumns: []string{"sequence", "transaction", "steps", "refusal_code", "state_hash", "call"}}
	for sequence := uint64(1); sequence <= head.Seq(); sequence++ {
		stored, err := node.GetSignedBlockBySeq(sequence)
		if err != nil {
			return nil, err
		}
		block, found := ledger.BlockFind(stored.HashHeader())
		if !found {
			return nil, fmt.Errorf("block %d is not checked", sequence)
		}
		for _, call := range block.LedgerBlockCalls {
			section.TextSectionEntries = append(section.TextSectionEntries, textsections.TextSectionEntry{TextSectionEntryText: fmt.Sprintf("%d %s %d %d %x %s",
				sequence, call.LedgerCallTransaction.Hex(), call.LedgerCallResult.CallResultStepCount, call.LedgerCallResult.CallResultRefusalCode, block.LedgerBlockStateHash, call.LedgerCallText)})
		}
	}
	return textsections.TextSectionsWrite(nil, []textsections.TextSection{section}), nil
}

// chainNodeOutputsWrite returns the unspent outputs of address that no
// unconfirmed transaction spends, one per line: the output, its droplets
// and its coin hours at the head time.
func chainNodeOutputsWrite(node *visor.Visor, addressText string) ([]byte, error) {
	address, err := cipher.DecodeBase58Address(addressText)
	if err != nil {
		return nil, err
	}
	head, err := chainNodeHead(node)
	if err != nil {
		return nil, err
	}
	unspents, err := node.GetUnspentsOfAddrs([]cipher.Address{address})
	if err != nil {
		return nil, err
	}
	spent, err := node.UnconfirmedSpendsOfAddresses([]cipher.Address{address})
	if err != nil {
		return nil, err
	}
	spentHashes := map[cipher.SHA256]bool{}
	for _, output := range spent[address] {
		spentHashes[output.Hash()] = true
	}
	section := textsections.TextSection{TextSectionName: chainNodeSectionOutputs, TextSectionColumns: []string{"output", "droplets", "hours"}}
	for _, output := range unspents[address] {
		if spentHashes[output.Hash()] {
			continue
		}
		hours, err := output.CoinHours(head.Time())
		if err != nil {
			return nil, err
		}
		section.TextSectionEntries = append(section.TextSectionEntries, textsections.TextSectionEntry{TextSectionEntryText: fmt.Sprintf("%s %d %d", output.Hash().Hex(), output.Body.Coins, hours)})
	}
	return textsections.TextSectionsWrite(nil, []textsections.TextSection{section}), nil
}

// chainNodeCallRun sends the call of --call as a transaction to the node of
// --node, signed with --secret-key. With --wait it waits for the block.
func chainNodeCallRun(options chainOptions) int {
	if options.chainOptionsCall == "" {
		return chainFail("call needs --call")
	}
	text := chain.CallText(chain.Call{CallFunction: options.chainOptionsCall, CallArguments: options.chainOptionsRest})
	return chainNodeTransactionSendRun(options, func(input cipher.SHA256, coins, hours uint64, key cipher.SecKey, burnFactor uint32) (coin.Transaction, error) {
		return fiberchain.TransactionCallMake(input, coins, hours, key, text, burnFactor)
	})
}

// chainNodeSplitRun splits the largest output of --secret-key into --count
// outputs, so the key can send as many calls into one block.
func chainNodeSplitRun(options chainOptions) int {
	count, err := strconv.Atoi(options.chainOptionsCount)
	if err != nil || count <= 0 {
		return chainFail("split needs --count above 0")
	}
	return chainNodeTransactionSendRun(options, func(input cipher.SHA256, coins, hours uint64, key cipher.SecKey, burnFactor uint32) (coin.Transaction, error) {
		return fiberchain.TransactionSplitMake(input, coins, hours, key, count, burnFactor)
	})
}

// chainNodeTransactionSendRun makes a transaction from the
// largest output of --secret-key on the node of --node with
// transactionMake and sends it.
func chainNodeTransactionSendRun(options chainOptions, transactionMake func(input cipher.SHA256, coins, hours uint64, key cipher.SecKey, burnFactor uint32) (coin.Transaction, error)) int {
	if options.chainOptionsNode == "" {
		return chainFail("--node is missing")
	}
	key, problem := chainSecretKeyRead(options.chainOptionsSecretKey)
	if problem != "" {
		return chainFail(problem)
	}
	state, err := chainNodeGet(options.chainOptionsNode, "/cx/state")
	if err != nil {
		return chainFail(err.Error())
	}
	values, problem := chainNodeSectionValues(state, chainNodeSectionState)
	if problem != "" {
		return chainFail(problem)
	}
	burnFactor, err := strconv.ParseUint(values["burn_factor"], 10, 32)
	if err != nil || burnFactor == 0 {
		return chainFail("the node gives no burn_factor")
	}
	outputs, err := chainNodeGet(options.chainOptionsNode, "/cx/outputs?address="+url.QueryEscape(cipher.MustAddressFromSecKey(key).String()))
	if err != nil {
		return chainFail(err.Error())
	}
	input, coins, hours, problem := chainNodeOutputLargest(outputs)
	if problem != "" {
		return chainFail(problem)
	}
	txn, err := transactionMake(input, coins, hours, key, uint32(burnFactor))
	if err != nil {
		return chainFail(err.Error())
	}
	encoded, err := txn.SerializeHex()
	if err != nil {
		return chainFail(err.Error())
	}
	answer, err := chainNodePost(options.chainOptionsNode, "/cx/transaction", encoded)
	if err != nil {
		return chainFail(err.Error())
	}
	fmt.Print(string(answer))
	if !options.chainOptionsWait {
		return valuetypes.CXSuccess
	}
	return chainNodeTransactionWait(options.chainOptionsNode, txn.Hash())
}

// chainNodeTransactionWait waits for the block of the transaction with hash
// on the node at base and prints its sequence and burned coin hours, and for
// a call its steps, refusal code and the state hash after the block.
func chainNodeTransactionWait(base string, hash cipher.SHA256) int {
	deadline := time.Now().Add(chainNodeWaitLimit)
	for {
		answer, err := chainNodeGet(base, "/cx/transaction?transaction="+hash.Hex())
		if err == nil {
			values, problem := chainNodeSectionValues(answer, chainNodeSectionTransaction)
			if problem != "" {
				return chainFail(problem)
			}
			fmt.Printf("sequence %s\nburned_hours %s\n", values["sequence"], values["burned_hours"])
			break
		}
		if !errors.Is(err, errChainNodeNotFound) {
			return chainFail(err.Error())
		}
		if time.Now().After(deadline) {
			return chainFail("the transaction is in no block after " + chainNodeWaitLimit.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	answer, err := chainNodeGet(base, "/cx/call?transaction="+hash.Hex())
	if errors.Is(err, errChainNodeNotFound) {
		return valuetypes.CXSuccess
	}
	if err != nil {
		return chainFail(err.Error())
	}
	values, problem := chainNodeSectionValues(answer, chainNodeSectionCall)
	if problem != "" {
		return chainFail(problem)
	}
	fmt.Printf("steps %s\nrefusal_code %s\nstate_hash %s\n", values["steps"], values["refusal_code"], values["state_hash"])
	if values["message"] != "" {
		fmt.Printf("message %s\n", values["message"])
	}
	return valuetypes.CXSuccess
}

// chainNodeOutputLargest returns the output with the most droplets of the
// outputs answer of a node.
func chainNodeOutputLargest(content []byte) (cipher.SHA256, uint64, uint64, string) {
	sections, err := textsections.TextSectionsRead(content)
	if err != nil {
		return cipher.SHA256{}, 0, 0, err.Error()
	}
	section, _ := textsections.TextSectionFind(sections, chainNodeSectionOutputs)
	var input cipher.SHA256
	var coins, hours uint64
	for _, entry := range section.TextSectionEntries {
		fields := strings.Fields(entry.TextSectionEntryText)
		if len(fields) != 3 {
			return input, 0, 0, "the node gives an output line " + strconv.Quote(entry.TextSectionEntryText)
		}
		entryCoins, coinsErr := strconv.ParseUint(fields[1], 10, 64)
		entryHours, hoursErr := strconv.ParseUint(fields[2], 10, 64)
		hash, hashErr := cipher.SHA256FromHex(fields[0])
		if coinsErr != nil || hoursErr != nil || hashErr != nil {
			return input, 0, 0, "the node gives an output line " + strconv.Quote(entry.TextSectionEntryText)
		}
		if entryCoins > coins && entryHours > 0 {
			input, coins, hours = hash, entryCoins, entryHours
		}
	}
	if coins == 0 {
		return input, 0, 0, "the key has no output with coins and coin hours that is not being spent"
	}
	return input, coins, hours, ""
}

// chainNodeStateRun prints the state of the node of --node.
func chainNodeStateRun(options chainOptions) int {
	if options.chainOptionsNode == "" {
		return chainFail("--node is missing")
	}
	content, err := chainNodeGet(options.chainOptionsNode, "/cx/state")
	if err != nil {
		return chainFail(err.Error())
	}
	fmt.Print(string(content))
	return valuetypes.CXSuccess
}

// errChainNodeNotFound is the error of a node that answers 404.
var errChainNodeNotFound = errors.New("not found")

// chainNodeClient asks the HTTP API of nodes.
var chainNodeClient = &http.Client{Timeout: 30 * time.Second}

// chainNodeGet returns the answer of the node at base to a GET of path.
func chainNodeGet(base, path string) ([]byte, error) {
	response, err := chainNodeClient.Get(strings.TrimSuffix(base, "/") + path)
	if err != nil {
		return nil, err
	}
	return chainNodeAnswer(response)
}

// chainNodePost returns the answer of the node at base to a POST of body to path.
func chainNodePost(base, path, body string) ([]byte, error) {
	response, err := chainNodeClient.Post(strings.TrimSuffix(base, "/")+path, "text/plain", strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	return chainNodeAnswer(response)
}

// chainNodeAnswer reads response, an error unless it is 200.
func chainNodeAnswer(response *http.Response) ([]byte, error) {
	defer response.Body.Close() //nolint:errcheck // read to the end
	content, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	case http.StatusOK:
		return content, nil
	case http.StatusNotFound:
		return nil, errChainNodeNotFound
	}
	return nil, fmt.Errorf("the node answers %s: %s", response.Status, bytes.TrimSpace(content))
}

// chainNodeSectionWrite returns one section name of key value lines in the
// CX text form, after the comment unless it is empty.
func chainNodeSectionWrite(comment, name string, values [][2]string) []byte {
	section := textsections.TextSection{TextSectionName: name, TextSectionColumns: []string{"key", "value"}}
	for _, value := range values {
		section.TextSectionEntries = append(section.TextSectionEntries, textsections.TextSectionEntry{TextSectionEntryText: value[0] + " " + value[1]})
	}
	var comments []string
	if comment != "" {
		comments = []string{comment}
	}
	return textsections.TextSectionsWrite(comments, []textsections.TextSection{section})
}

// chainNodeSectionValues reads the key value lines of the section name of
// content. A value is the rest of its line after the key.
func chainNodeSectionValues(content []byte, name string) (map[string]string, string) {
	sections, err := textsections.TextSectionsRead(content)
	if err != nil {
		return nil, err.Error()
	}
	section, found := textsections.TextSectionFind(sections, name)
	if !found {
		return nil, "no [" + name + "] section"
	}
	values := map[string]string{}
	for _, entry := range section.TextSectionEntries {
		key, value, _ := strings.Cut(entry.TextSectionEntryText, " ")
		values[key] = value
	}
	return values, ""
}
