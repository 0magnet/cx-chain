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
