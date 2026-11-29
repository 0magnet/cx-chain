# CX chains

A CX chain keeps the state of a CX program and changes it only by calls to
functions already in that state. Any node that starts from the same program
and runs the same calls reaches the same state hash, so a node checks a chain
by replaying it. This replaces the 2019 and 2020 chains, which merged new code
into the state and never ran it again on the peers.

## Chain spec

The spec pins what is stored in the state image and so changes its hash. It
is a file in the CX text form. `cx chain spec` prints one for this cx with the
default memory sizes.

```
# CX chain spec, see docs/Chain.md
[chain] key value
language_version 2611290004
heap_initial 2097152
heap_max 67108864
stack_size 1048576
```

- `language_version` must be the version this cx runs. A state image holds
  the version, and opcode numbers can change between versions.
- `heap_initial`, `heap_max` and `stack_size` are the bytes that
  `-heap-initial`, `-heap-max` and `-stack-size` set. The image holds them
  too, and a state made with other sizes is refused.

The pointer size is in the image as well, so a `ptr64` build cannot load the
state of a default build.

## State

The state is the serialized program with its memory, as `serialize(#{})`
writes it, in a canonical form. After every step the stack is cleared and
the call stack emptied, as no frame is live between two calls. Globals, the
data segment and the heap stay, so slices and strs survive. The state hash is
the sha256 of the state file.

A damaged state is refused, never run. `ast.Deserialize` checks the sections
and then every reference from one table of the program to another, such as
a package index or a function Gid, and fails with an error naming the first
one that is not in the program. `TestChainStateDamaged` applies a call to
damaged states.

## Chain mode

Genesis and every call run in chain mode, so the same state and call give
the same next state on every host, native or js/wasm, 32 or 64 bit.

- A program that uses a system library is refused before it runs: `file`,
  `net`, `osproc`, `cipher`, `terminal`, `reflect`, `serialize`, `meta`,
  `cxir` and `compiler`. So is anything of `sys/os` such as `sys/time`, and
  the graphics libraries. A chain program reads nothing of its host.
- The float functions that Go computes with assembly on some hosts are
  refused: `pow`, `sin`, `cos`, `asin`, `acos`, `log`, `log2` and `log10`
  of `f32` and `f64`. Arithmetic, `sqrt`, `abs`, `min` and `max` are exact
  and allowed.
- `i32.rand` and the other rand functions draw from ChaCha8 seeded with the
  hash of the state the step starts from. Genesis starts from the compiled
  program before it runs. The seed is not stored, as the state gives it.
- No library is enabled in the state, whatever the flags of cx, so the
  image does not depend on them.
- Only the old loop runs a chain, as vm has no heap.

## Commands

```
cx chain genesis --spec spec.txt -o state.cxstate program.cx
cx chain apply --spec spec.txt --state state.cxstate --call bc.add 5 "in"
```

`genesis` compiles the program, runs `*init` and `main` once and writes the
state. `apply` loads the state, calls the function with the arguments and
writes the next state, over `--state` unless `-o` names another file. Both
print the state hash on the last line of stdout, after what the program
prints.

A call names `package.function`. Its arguments are text, read as the type of
each parameter: `bool`, the integer types, `f32`, `f64` and `str`. A function
that takes another type cannot be called. A call that fails, a runtime error
or a failed assert, gives no state.

The examples are in `tests/examples/chain`.

## Two nodes

Node A publishes a chain, and node B checks it by replay. The log is a
plain file for now.

```
cx chain key > key.txt
awk '/^secret_key/ { print $2 }' key.txt > secret.hex
cx chain publish --spec spec.txt --calls counter.calls --secret-key secret.hex -o counter.cxlog counter.cx
cx chain replay --spec spec.txt --log counter.cxlog --public-key <public_key from key.txt> counter.cx
```

`publish` runs genesis and then each call of the calls file, one per line,
and writes one entry per step. `replay` compiles the program itself, runs
genesis and every call again, and prints the sequence number and state hash
of each step. It refuses the first entry, with exit code 64, whose
signature does not verify with the public key, whose sequence number is out
of order, whose previous hash is not where the replay is, or whose state hash
is not the one the replay reaches. A publisher that signs a wrong state is
caught by the last check.

The log is in the CX text form, one entry per line:

```
[entries] sequence previous-hash state-hash signature call
0 <hash of the compiled program> <genesis hash> <signature>
1 <genesis hash> <hash> <signature> bc.incCounter
```

An entry is signed with secp256k1 of Skycoin's `cipher` package over the
sha256 of a domain string, the sequence number, both hashes and the call
text. Entry 0 is genesis and has no call. Its previous hash is the hash of
the compiled program before it runs, which seeds the rand functions of
genesis.

`make test-wasm` runs `check-chain-wasm.sh`: the native cx publishes the four
examples, cx.wasm under Node replays them and must print the same, and a log
with one call changed is refused. `TestChainTwoNodes` and
`TestChainTamperedRefused` do the same in Go.

## Not done yet

- Gas. A call runs until it ends. `-tags cxopcount` counts operations but
  sets no budget, so a call that loops forever stops the chain.
- Version upgrades. A chain is pinned to one language version, and a newer
  cx refuses its state. Moving a chain needs a re-encoding of the state.
- Open participation. One publisher key signs every entry and decides the
  order of calls. Nodes check the publisher but do not agree on order among
  themselves.
- Transport. The log moves as a file. Sending it over Skywire comes later.
- Size. Every state is the whole image, about 7 to 10 KB for the examples,
  code included. There is no delta and no split of code from data.
- Floats that do not fit the integer type they are converted to give a
  result that Go leaves to the host. No example does this.
- Calls take atomic arguments only, not slices, arrays or structs.
