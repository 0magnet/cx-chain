# cx-chain

cx-chain runs a CX program as the state of a chain. Genesis compiles the
program and runs it once. After that the state changes only by calls to
functions already in it, and any node that starts from the same program and
runs the same calls reaches the same state hash. A publisher signs a log of
the calls, and a node checks it by replaying it. The design is in
[docs/Chain.md](docs/Chain.md).

The code was the `cx chain` command and the `t5-cx-runtime-chain` package of
[skycoin-cx](https://github.com/skycoin/skycoin-cx). It moved here because a
chain is not part of the language. cx-chain imports cx, and cx imports
nothing of cx-chain.

## Layout

| Path | What it holds |
|---|---|
| `.` | the cx-chain command |
| `cx-chain.state` | the chain spec, the steps, the calls, the signed log and the refusals, Go package `chain` |
| `cx-chain.examples` | the example programs and their calls |
| `docs/Chain.md` | the design, the spec, chain mode and the log format |

## Build and use

Needs Go 1.27.4 or later.

```
go install github.com/skycoin/cx-chain@latest
cx-chain spec > spec.txt
cx-chain genesis --spec spec.txt -o counter.cxstate cx-chain.examples/counter.cx
cx-chain apply --spec spec.txt --state counter.cxstate --call bc.incCounter
```

`cx-chain --help` lists every command and flag.

## Checks

```
make vet test lint
make test-386 test-wasm
```

`make test-386` checks that a GOARCH=386 build publishes the examples with
the step counts and hashes of the native build. `make test-wasm` replays the
logs of the native build with cx-chain.wasm under Node.

go.mod pins github.com/skycoin/skycoin-cx at a commit of its main branch. A
change of the CX language version changes the state hashes, so a bump of
that pin is checked by these tests.
