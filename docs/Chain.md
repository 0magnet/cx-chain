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
