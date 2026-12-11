# CX chains

A CX chain keeps the state of a CX program and changes it only by calls to
functions already in that state. Any node that starts from the same program
and runs the same calls reaches the same state hash, so a node checks a chain
by replaying it. This replaces the 2019 and 2020 chains, which merged new code
into the state and never ran it again on the peers.

## Chain spec

The spec pins what is stored in the state image and so changes its hash. It
is a file in the CX text form. `cx-chain spec` prints one for this cx with the
default memory sizes.

```
# CX chain spec, see docs/Chain.md
[chain] key value
language_version 2611290004
heap_initial 2097152
heap_max 67108864
stack_size 1048576
step_limit 10000000
spec_version 2
```

- `language_version` must be the version this cx runs. A state image holds
  the version, and opcode numbers can change between versions.
- `heap_initial`, `heap_max` and `stack_size` are the bytes that
  `-heap-initial`, `-heap-max` and `-stack-size` set. The image holds them
  too, and a state made with other sizes is refused.
- `step_limit` is the most steps genesis or one call may take, see Steps.
  It is not in the image, but a node with a lower limit refuses a call the
  publisher ran, so every node of a chain uses the spec of the chain.
- `spec_version` names the rules of chain mode, see Chain mode. A spec
  without it is version 1, so the specs and logs made before version 2
  replay as they did. `cx-chain spec` prints version 2.

The pointer size is in the image as well, so a `ptr64` build cannot load the
state of a default build.

A spec may also have a `[calls]` section that lists the functions a call
may name, one per line, as `package.function` or as `package.*` for every
function of a package. A call to a function it does not list is refused
with `RefusalCodeCallNotListed`. A spec without the section lets a call
name any function in the state, as before, and writes the same text.

```
[calls] function
token.*
main.status
```

## State

The state is the serialized program with its memory, as `serialize(#{})`
writes it, in a canonical form. After every step the stack is cleared and
the call stack emptied, as no frame is live between two calls. Globals, the
data segment and the heap stay, so slices and strs survive. The state hash is
the sha256 of the state file.

The image holds every package of the program, each with its globals,
functions and structs. A chain program can be split into packages, each in
a directory of its own, as `cx-chain.examples/bank` is: `main.cx`,
`ledger/ledger.cx` and `token/token.cx`. The packages sit in the image in
the order their first file is compiled, and the globals of a package in the
order they are declared, file by file. A chain compiles its files in a
fixed order, see Commands, so for one package per directory the packages
are in the order of their directory paths. A chain of one file gives the
same image and hashes as before packages could sit in directories, and so
does a chain of the files of one directory given in the order of their
names. Before, files given in another order gave another state.

A damaged state is refused, never run. `ast.Deserialize` checks the sections
and then every reference from one table of the program to another, such as
a package index or a function Gid, and fails with an error naming the first
one that is not in the program. `TestFunctionalChainStateDamaged` applies a call to
damaged states.

## Chain mode

Genesis and every call run in chain mode, so the same state and call give
the same next state on every host, native or js/wasm, 32 or 64 bit.

- A program that uses a system library is refused before it runs: `file`,
  `net`, `osproc`, `cipher`, `terminal`, `reflect`, `serialize`, `meta`,
  `cxir` and `compiler`. So is anything of `sys/os` such as `sys/time`, and
  the graphics libraries. A chain program reads nothing of its host.
- In a spec of version 2 a program that uses `f32` or `f64` is refused
  before it runs (decision D194). That is a float literal, a variable,
  parameter, global, const or struct field of a float type, a slice or
  array of one, a conversion to or from a float such as `i32.f32`, and every
  float function. The refusal names the function, global, const or
  struct. Use integer arithmetic instead, such as `len(pop) * 3 / 10` for
  30 percent.
- In a spec of version 1 floats are allowed, but the float functions that
  Go computes with assembly on some hosts are refused: `pow`, `sin`, `cos`,
  `asin`, `acos`, `log`, `log2` and `log10` of `f32` and `f64`.
- `i32.rand` and the other rand functions draw from ChaCha8 seeded with the
  hash of the state the step starts from. Genesis starts from the compiled
  program before it runs. The seed is not stored, as the state gives it.
- No library is enabled in the state, whatever the flags of cx, so the
  image does not depend on them.
- A compile-time `#if` may not read `cx.OS`, `cx.ARCH` or `cx.Executor`,
  even in a branch not taken, since they depend on the host. `cx-chain`
  compiles with `CompileTargetHostIndependent` set, so `cx.HostIndependent`
  is true and `cx.LibraryEnabled` false for every library, and the branch
  kept depends only on the source and the language version. See the
  Compile-time if section of the language guide of skycoin-cx.
- Only the old loop runs a chain, as vm has no heap.
- A program with a cycle of calls is refused at genesis and at every apply,
  with `RefusalCodeRecursion` and a message naming the cycle, such as
  `bc.even -> bc.odd -> bc.even`. A function that calls itself is a cycle
  too. The cycles are found by `ir.CallGraphBuild`, the analysis of the
  recursion warning of `cx build` (decision D144). Outside chain mode
  recursion stays allowed.

## Steps

A call cannot hang the chain (decision D180). A step is one expression the
old loop runs, in `CXCall.Call`, that is not a line marker: an operator, a
jump, a declaration or a call of a CX function. A return is not a step. The
same state and call take the same steps on every host, native, 386 or
js/wasm, and in every build, as the count does not depend on the
`cxopcount` tag. Outside a chain the limit is 0 and nothing is counted.

Genesis counts `*init` and `main`. A call counts its function and every
function it calls, in any package. A run that reaches `step_limit` stops with the runtime
error `CX_RUNTIME_STEP_LIMIT` (13) and is refused with
`RefusalCodeStepLimit`. The call gives no state, so the state stays as it
was, and the next call runs on it.

The default of 10000000 is about 245 times the longest step of the
examples, a `genetic.cx` call of 40799 steps, and takes about 0.8 seconds
on the native old loop and 4 seconds on cx-chain.wasm under Node.

| example | genesis | calls |
|---|---|---|
| counter | 0 | 2 2 2 2 |
| genetic | 1239 | 40669 40756 40799 |
| slices | 71 | 2 2 82 |
| contract | 22 | 1 1 29 |
| bank | 36 | 49 87 32 59 254 33 33 |

Steps are not priced. The fee of a call will be the coin hours Skycoin
burns for each transaction once calls ride a fiber chain (D180).

## Commands

```
cx-chain genesis --spec spec.txt -o state.cxstate program.cx
cx-chain apply --spec spec.txt --state state.cxstate --call bc.add 5 "in"
```

`genesis` compiles the program, runs `*init` and `main` once and writes the
state. `apply` loads the state, calls the function with the arguments and
writes the next state, over `--state` unless `-o` names another file. Both
print the state hash on the last line of stdout, after what the program
prints.

A chain command takes source files and directories, and a directory gives
every `.cx` file below it. Each file is compiled under its path below the
deepest directory that holds all of them, with `/` between directories,
such as `ledger/ledger.cx`, and the files are compiled in the order of that
name. The compiled program stores the names, so the same tree at another
path, or its files given in another order, gives the same program hash and
states. The files of one directory keep their base names. A chain program
imports only packages whose files it gives, and an import that would be
read from `CXPATH` of the host is a compile error, as cx-chain sets
`CompileTargetSourcesClosed`.

A call names `package.function`, and a function of `main` may be named
alone, so `status` is `main.status`. Its arguments are text, read as the type of
each parameter: `bool`, the integer types, `str`, and `f32` and `f64` in a
spec of version 1. A function that takes another type cannot be called. A
call that fails, a runtime error, a failed assert or the step limit, gives
no state.

The examples are in `cx-chain.examples`. `bank` is a directory of
three packages, whose calls in `bank.calls` go to each of them.

## Two nodes

Node A publishes a chain, and node B checks it by replay. The log is a
plain file for now.

```
cx-chain key > key.txt
awk '/^secret_key/ { print $2 }' key.txt > secret.hex
cx-chain publish --spec spec.txt --calls counter.calls --secret-key secret.hex -o counter.cxlog counter.cx
cx-chain replay --spec spec.txt --log counter.cxlog --public-key <public_key from key.txt> counter.cx
```

`publish` runs genesis and then each call of the calls file, one per line,
and writes one entry per step. `replay` compiles the program itself, runs
genesis and every call again, and prints the sequence number, step count
and state hash of each step, as `publish` does. It refuses the first entry,
with exit code 64, whose signature does not verify with the public key,
whose sequence number is out of order, whose previous hash is not where the
replay is, whose state hash is not the one the replay reaches, or whose step
count is not the one the replay takes. A publisher that signs a wrong state is
caught by the last check.

The log is in the CX text form, format 2, one entry per line:

```
[log] key value
format 2

[entries] sequence previous-hash state-hash steps signature call
0 <hash of the compiled program> <genesis hash> <steps> <signature>
1 <genesis hash> <hash> <steps> <signature> bc.incCounter
```

An entry is signed with secp256k1 of Skycoin's `cipher` package over the
sha256 of the domain string `cx chain log entry 2`, the sequence number,
both hashes, the step count and the call text. Format 1 had no `[log]`
section and no steps, and is refused with a message that says so. Publish
such a chain again. Entry 0 is genesis and has no call. Its previous hash is the hash of
the compiled program before it runs, which seeds the rand functions of
genesis.

The signature is the only part of a log that differs between two publishes of
the same calls. Skycoin signs with a random nonce from crypto/rand
(newSigningNonce in src/cipher/secp256k1-go/secp256k1.go), not the RFC 6979
nonce of the hash and key. The signed hash and the state hashes hold no
signature, so the state hashes and step counts of every entry are the same on
each publish.

`make test-wasm` runs `check-chain-wasm.sh`: the native cx-chain publishes the
examples, cx-chain.wasm under Node replays them and must print the same, and a log
with one call changed is refused. `TestFunctionalChainTwoNodes` and
`TestFunctionalChainTamperedRefused` do the same in Go.

## Refusal codes

| code | name | refused |
|---|---|---|
| 2001 | `RefusalCodeSpec` | a spec that does not parse or does not fit this cx |
| 2002 | `RefusalCodeState` | a state that does not load or has other memory sizes |
| 2003 | `RefusalCodeCall` | a call that names no function or gives bad arguments |
| 2004 | `RefusalCodeRun` | a run that ends with a runtime error or a failed assert |
| 2005 | `RefusalCodeOperation` | a program that uses an operation chain mode forbids |
| 2006 | `RefusalCodeEntry` | a log entry that does not verify or replay |
| 2007 | `RefusalCodeStepLimit` | a run that reaches `step_limit` |
| 2008 | `RefusalCodeRecursion` | a program with a cycle of calls |
| 2009 | `RefusalCodeCallNotListed` | a call to a function the `[calls]` section of the spec does not list |

Replay wraps the refusal of a step in `RefusalCodeEntry`.

## Not done yet

- Version upgrades. A chain is pinned to one language version, and a newer
  cx refuses its state. Moving a chain needs a re-encoding of the state.
- Open participation. One publisher key signs every entry and decides the
  order of calls. Nodes check the publisher but do not agree on order among
  themselves.
- Transport. The log moves as a file. Sending it over Skywire comes later.
  [skycoin-cx-fiber](https://github.com/skycoin/skycoin-cx-fiber) runs the same calls on a Skycoin
  fiber chain instead, which orders, signs and charges for them.
- Size. Every state is the whole image, about 7 to 10 KB for the examples,
  code included. There is no delta and no split of code from data.
- A chain of spec version 1 may convert a float that does not fit the
  integer type it is converted to, whose result Go leaves to the host. Spec
  version 2 has no floats.
- Calls take atomic arguments only, not slices, arrays or structs.
- Pricing. Steps are counted and capped but cost nothing. Metered fees wait
  until open submission or several publishers need them (D180).
