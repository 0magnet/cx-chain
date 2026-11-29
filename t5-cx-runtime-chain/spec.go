package chain

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	textsections "github.com/skycoin/skycoin-cx/t0-cx-core-textsections"
	"github.com/skycoin/skycoin-cx/t0-cx-core-valuetypes"
	"github.com/skycoin/skycoin-cx/t1-cx-core-opcodetable"
)

// Spec pins what makes the state image of a chain the same on every
// node: the language version and the memory sizes, which are all stored in
// the image, and the most steps one call may take.
type Spec struct {
	SpecLanguageVersion int64
	SpecHeapInitial     valuetypes.Pointer
	SpecHeapMax         valuetypes.Pointer
	SpecStackSize       valuetypes.Pointer
	SpecStepLimit       uint64
}

// SpecStepLimitDefault is the step_limit cx chain spec prints, about 245
// times the longest step of the examples, a genetic.cx call of 40928 steps,
// and under a second of the native old loop, see docs/Chain.md.
const SpecStepLimitDefault = 10_000_000

// chainSpecSection names the section of a chain spec file.
const chainSpecSection = "chain"

// Keys of the chain spec section.
const (
	chainSpecKeyLanguageVersion = "language_version"
	chainSpecKeyHeapInitial     = "heap_initial"
	chainSpecKeyHeapMax         = "heap_max"
	chainSpecKeyStackSize       = "stack_size"
	chainSpecKeyStepLimit       = "step_limit"
)

// SpecRead reads a chain spec in the CX text form, a [chain] section
// with one key and value per line. Every key must be there once.
func SpecRead(content []byte) (Spec, *Refusal) {
	var spec Spec
	sections, err := textsections.TextSectionsRead(content)
	if err != nil {
		return spec, refusalNew(RefusalCodeSpec, "chain spec: %v", err)
	}
	seen := map[string]bool{}
	for _, section := range sections {
		if section.TextSectionName != chainSpecSection {
			return spec, refusalNew(RefusalCodeSpec, "chain spec: unknown section [%s]", section.TextSectionName)
		}
		for _, entry := range section.TextSectionEntries {
			fields := strings.Fields(entry.TextSectionEntryText)
			if len(fields) != 2 {
				return spec, refusalNew(RefusalCodeSpec, "chain spec line %d: want a key and a value", entry.TextSectionEntryLine)
			}
			value, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || value <= 0 {
				return spec, refusalNew(RefusalCodeSpec, "chain spec line %d: %q is not a positive number", entry.TextSectionEntryLine, fields[1])
			}
			if seen[fields[0]] {
				return spec, refusalNew(RefusalCodeSpec, "chain spec line %d: %s is given twice", entry.TextSectionEntryLine, fields[0])
			}
			seen[fields[0]] = true
			if fields[0] != chainSpecKeyLanguageVersion && fields[0] != chainSpecKeyStepLimit && value > math.MaxInt32 {
				return spec, refusalNew(RefusalCodeSpec, "chain spec line %d: %s is above %d", entry.TextSectionEntryLine, fields[0], math.MaxInt32)
			}
			switch fields[0] {
			case chainSpecKeyLanguageVersion:
				spec.SpecLanguageVersion = value
			case chainSpecKeyHeapInitial:
				spec.SpecHeapInitial = specMemorySize(value)
			case chainSpecKeyHeapMax:
				spec.SpecHeapMax = specMemorySize(value)
			case chainSpecKeyStackSize:
				spec.SpecStackSize = specMemorySize(value)
			case chainSpecKeyStepLimit:
				spec.SpecStepLimit = uint64(value)
			default:
				return spec, refusalNew(RefusalCodeSpec, "chain spec line %d: unknown key %s", entry.TextSectionEntryLine, fields[0])
			}
		}
	}
	for _, key := range []string{chainSpecKeyLanguageVersion, chainSpecKeyHeapInitial, chainSpecKeyHeapMax, chainSpecKeyStackSize, chainSpecKeyStepLimit} {
		if !seen[key] {
			return spec, refusalNew(RefusalCodeSpec, "chain spec: %s is missing", key)
		}
	}
	return spec, SpecCheck(spec)
}

// specMemorySize returns a memory size of a spec, which SpecRead has
// checked to be at most math.MaxInt32, as a Pointer.
func specMemorySize(value int64) valuetypes.Pointer {
	if value < 0 || value > math.MaxInt32 {
		return 0
	}
	return valuetypes.Pointer(value)
}

// SpecWrite returns spec in the form SpecRead reads.
func SpecWrite(spec Spec) []byte {
	section := textsections.TextSection{TextSectionName: chainSpecSection, TextSectionColumns: []string{"key", "value"}}
	for _, line := range []string{
		fmt.Sprintf("%s %d", chainSpecKeyLanguageVersion, spec.SpecLanguageVersion),
		fmt.Sprintf("%s %d", chainSpecKeyHeapInitial, spec.SpecHeapInitial),
		fmt.Sprintf("%s %d", chainSpecKeyHeapMax, spec.SpecHeapMax),
		fmt.Sprintf("%s %d", chainSpecKeyStackSize, spec.SpecStackSize),
		fmt.Sprintf("%s %d", chainSpecKeyStepLimit, spec.SpecStepLimit),
	} {
		section.TextSectionEntries = append(section.TextSectionEntries, textsections.TextSectionEntry{TextSectionEntryText: line})
	}
	return textsections.TextSectionsWrite([]string{"CX chain spec, see docs/Chain.md"}, []textsections.TextSection{section})
}

// SpecCheck returns nil when this cx can run a chain with spec: the
// language version is the one it runs, and the memory sizes are what the
// flags of cx would set.
func SpecCheck(spec Spec) *Refusal {
	if spec.SpecLanguageVersion != opcodetable.LanguageVersionCurrent {
		return refusalNew(RefusalCodeSpec, "chain spec: language version %d, this cx runs %d", spec.SpecLanguageVersion, opcodetable.LanguageVersionCurrent)
	}
	if spec.SpecStepLimit == 0 {
		return refusalNew(RefusalCodeSpec, "chain spec: step_limit is 0, a call would have no limit")
	}
	if spec.SpecHeapInitial > spec.SpecHeapMax {
		return refusalNew(RefusalCodeSpec, "chain spec: heap_initial %d is above heap_max %d", spec.SpecHeapInitial, spec.SpecHeapMax)
	}
	if spec.SpecHeapMax > opcodetable.EscapeOffsetFlag/2 || spec.SpecStackSize > opcodetable.EscapeOffsetFlag/4 {
		return refusalNew(RefusalCodeSpec, "chain spec: heap_max is at most %d and stack_size at most %d", opcodetable.EscapeOffsetFlag/2, opcodetable.EscapeOffsetFlag/4)
	}
	return nil
}

// SpecMemoryApply sets the memory sizes of the run to those of spec,
// as -heap-initial, -heap-max and -stack-size do. It goes before the
// program is made or loaded.
func SpecMemoryApply(spec Spec) {
	opcodetable.HeapSizeInit = spec.SpecHeapInitial
	opcodetable.MaxHeapSize = spec.SpecHeapMax
	opcodetable.StackSize = spec.SpecStackSize
}
