package chain

import (
	"crypto/sha256"
	"math/rand/v2"

	"github.com/skycoin/skycoin-cx/t1-cx-core-opcodetable"
	"github.com/skycoin/skycoin-cx/t3-cx-core-ast"
)

// modeOperationsHostDependent names the opcodes outside the libraries whose
// result can differ between hosts. Go computes these float functions with
// assembly on some hosts and in Go on others.
var modeOperationsHostDependent = map[string]bool{
	"f32.pow": true, "f32.acos": true, "f32.cos": true, "f32.asin": true, "f32.sin": true, "f32.log": true, "f32.log2": true, "f32.log10": true,
	"f64.pow": true, "f64.acos": true, "f64.cos": true, "f64.asin": true, "f64.sin": true, "f64.log": true, "f64.log2": true, "f64.log10": true,
}

// modeRefusal returns why prgrm cannot run in chain mode, or nil. A chain
// program uses no system library, nothing of sys/os such as sys/time, no
// graphics and no float function that depends on the host. The checks run
// once on the program, as the loader checks libraries (decision D119).
func modeRefusal(prgrm *ast.CXProgram) *Refusal {
	for library, used := range prgrm.ProgramLibrariesUsed {
		if used {
			return refusalNew(RefusalCodeOperation, "a chain program cannot call the library %s", opcodetable.LibraryNameOf(library))
		}
	}
	for index := 0; index < prgrm.CXProgramFunctionSlotCount(); index++ {
		fn := prgrm.CXProgramFunctionSlotLive(index)
		if fn == nil || fn.AtomicOPCode == 0 {
			continue
		}
		code := fn.AtomicOPCode
		row, found := opcodetable.OpcodeLifecycleLiveByNumber(code)
		name := row.Name
		if !found {
			name = "a deprecated opcode"
		}
		switch group := opcodetable.OpcodeSignatureOf(code).OpcodeSignatureGroup; {
		case opcodetable.OpcodeLibraryOf(code) != 0:
			return refusalNew(RefusalCodeOperation, "a chain program cannot call %s of the library %s", name, opcodetable.LibraryNameOf(opcodetable.OpcodeLibraryOf(code)))
		case group != opcodetable.OpcodeGroupCore && group != opcodetable.OpcodeGroupRegexp:
			return refusalNew(RefusalCodeOperation, "a chain program cannot call %s, which reads the host", name)
		case modeOperationsHostDependent[name]:
			return refusalNew(RefusalCodeOperation, "a chain program cannot call %s, whose result depends on the host", name)
		}
	}
	return nil
}

// modeLibrariesClear enables no library for prgrm, so the image does not
// depend on the flags of cx.
func modeLibrariesClear(prgrm *ast.CXProgram) {
	prgrm.ProgramLibrariesEnabled = [opcodetable.LibraryCount]bool{}
	prgrm.ProgramOperationsEnabled = opcodetable.OpcodeSet{}
}

// modeRandomSeed makes the rand opcodes of prgrm draw from ChaCha8 seeded
// with the hash of the state a step starts from, so every node draws the
// same numbers and the next step draws others.
func modeRandomSeed(prgrm *ast.CXProgram, previousHash [sha256.Size]byte) {
	prgrm.ProgramRandomSource = rand.NewChaCha8(previousHash)
}
