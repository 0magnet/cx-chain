package chain

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/skycoin/skycoin/src/cipher"

	textsections "github.com/skycoin/skycoin-cx/t0-cx-core-textsections"
	"github.com/skycoin/skycoin-cx/t3-cx-core-ast"
)

// LogEntry is one signed entry of a chain log, a step written down: its
// sequence number, the hash it starts from, the hash it ends with and the
// call. Sequence 0 is genesis, which has no call.
type LogEntry struct {
	LogEntrySequence     uint64
	LogEntryPreviousHash [sha256.Size]byte
	LogEntryStateHash    [sha256.Size]byte
	LogEntryCall         string
	LogEntrySignature    cipher.Sig
}

// logEntryDomain starts the bytes an entry signs, so a signature over an
// entry is never valid for anything else.
const logEntryDomain = "cx chain log entry 1\n"

// logSection names the section of a log file.
const logSection = "entries"

// LogEntryHash returns the hash an entry is signed over: the sha256 of the
// domain, the sequence number, both state hashes and the call text.
func LogEntryHash(entry LogEntry) cipher.SHA256 {
	message := []byte(logEntryDomain)
	message = binary.BigEndian.AppendUint64(message, entry.LogEntrySequence)
	message = append(message, entry.LogEntryPreviousHash[:]...)
	message = append(message, entry.LogEntryStateHash[:]...)
	message = append(message, entry.LogEntryCall...)
	return cipher.SumSHA256(message)
}

// LogEntrySign returns entry made from step and signed with secretKey.
func LogEntrySign(sequence uint64, call string, step Step, secretKey cipher.SecKey) (LogEntry, *Refusal) {
	entry := LogEntry{LogEntrySequence: sequence, LogEntryPreviousHash: step.StepPreviousHash, LogEntryStateHash: step.StepHash, LogEntryCall: call}
	signature, err := cipher.SignHash(LogEntryHash(entry), secretKey)
	if err != nil {
		return entry, refusalNew(RefusalCodeEntry, "entry %d does not sign: %v", sequence, err)
	}
	entry.LogEntrySignature = signature
	return entry, nil
}

// LogEntryVerify returns nil when publicKey signed entry.
func LogEntryVerify(entry LogEntry, publicKey cipher.PubKey) *Refusal {
	if err := cipher.VerifyPubKeySignedHash(publicKey, entry.LogEntrySignature, LogEntryHash(entry)); err != nil {
		return refusalNew(RefusalCodeEntry, "the signature does not verify: %v", err)
	}
	return nil
}

// LogWrite returns entries in the CX text form, one line per entry.
func LogWrite(entries []LogEntry) []byte {
	section := textsections.TextSection{TextSectionName: logSection, TextSectionColumns: []string{"sequence", "previous-hash", "state-hash", "signature", "call"}}
	for _, entry := range entries {
		line := fmt.Sprintf("%d %x %x %s", entry.LogEntrySequence, entry.LogEntryPreviousHash, entry.LogEntryStateHash, entry.LogEntrySignature.Hex())
		if entry.LogEntryCall != "" {
			line += " " + entry.LogEntryCall
		}
		section.TextSectionEntries = append(section.TextSectionEntries, textsections.TextSectionEntry{TextSectionEntryText: line})
	}
	return textsections.TextSectionsWrite([]string{"CX chain log, see docs/Chain.md"}, []textsections.TextSection{section})
}

// LogRead reads the entries LogWrite writes. It checks the form of each
// line, not the signatures or the hashes, which LogReplay checks.
func LogRead(content []byte) ([]LogEntry, *Refusal) {
	sections, err := textsections.TextSectionsRead(content)
	if err != nil {
		return nil, refusalNew(RefusalCodeEntry, "chain log: %v", err)
	}
	var entries []LogEntry
	for _, section := range sections {
		if section.TextSectionName != logSection {
			return nil, refusalNew(RefusalCodeEntry, "chain log: unknown section [%s]", section.TextSectionName)
		}
		for _, line := range section.TextSectionEntries {
			entry, problem := logEntryParse(line.TextSectionEntryText)
			if problem != nil {
				return nil, refusalNew(RefusalCodeEntry, "chain log line %d: %s", line.TextSectionEntryLine, problem.RefusalMessage)
			}
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// logEntryParse reads one entry line of a log.
func logEntryParse(text string) (LogEntry, *Refusal) {
	var entry LogEntry
	fields := strings.SplitN(text, " ", 5)
	if len(fields) < 4 {
		return entry, refusalNew(RefusalCodeEntry, "want a sequence, two hashes, a signature and a call")
	}
	sequence, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return entry, refusalNew(RefusalCodeEntry, "%q is not a sequence number", fields[0])
	}
	entry.LogEntrySequence = sequence
	for index, hash := range []*[sha256.Size]byte{&entry.LogEntryPreviousHash, &entry.LogEntryStateHash} {
		decoded, err := hex.DecodeString(fields[1+index])
		if err != nil || len(decoded) != sha256.Size {
			return entry, refusalNew(RefusalCodeEntry, "%q is not a sha256 hash", fields[1+index])
		}
		copy(hash[:], decoded)
	}
	signature, err := cipher.SigFromHex(fields[3])
	if err != nil {
		return entry, refusalNew(RefusalCodeEntry, "%q is not a signature", fields[3])
	}
	entry.LogEntrySignature = signature
	if len(fields) == 5 {
		entry.LogEntryCall = fields[4]
	}
	return entry, nil
}

// LogPublish runs genesis on the compiled prgrm and then calls, the work
// of the node that publishes a chain, and returns every step and its
// entry signed with secretKey.
func LogPublish(prgrm *ast.CXProgram, spec Spec, calls []Call, secretKey cipher.SecKey) ([]Step, []LogEntry, *Refusal) {
	step, problem := StepGenesis(prgrm, spec)
	if problem != nil {
		return nil, nil, problem
	}
	steps := []Step{step}
	entry, problem := LogEntrySign(0, "", step, secretKey)
	if problem != nil {
		return nil, nil, problem
	}
	entries := []LogEntry{entry}
	for index, call := range calls {
		step, problem = StepApply(step.StepState, spec, call)
		if problem != nil {
			return steps, entries, problem
		}
		entry, problem = LogEntrySign(uint64(index+1), CallText(call), step, secretKey)
		if problem != nil {
			return steps, entries, problem
		}
		steps = append(steps, step)
		entries = append(entries, entry)
	}
	return steps, entries, nil
}

// LogReplay checks entries from scratch, the work of every other node: it
// runs genesis on the compiled prgrm and then the call of each entry, and
// refuses the first entry that publicKey did not sign, that is out of
// order, or whose hashes are not the ones the replay reaches. It returns
// the steps up to the refused entry.
func LogReplay(prgrm *ast.CXProgram, spec Spec, entries []LogEntry, publicKey cipher.PubKey) ([]Step, *Refusal) {
	var steps []Step
	var step Step
	for index, entry := range entries {
		if problem := LogEntryVerify(entry, publicKey); problem != nil {
			return steps, refusalNew(RefusalCodeEntry, "entry %d: %s", index, problem.RefusalMessage)
		}
		if entry.LogEntrySequence != uint64(index) {
			return steps, refusalNew(RefusalCodeEntry, "entry %d has sequence %d", index, entry.LogEntrySequence)
		}
		var problem *Refusal
		if index == 0 {
			if entry.LogEntryCall != "" {
				return steps, refusalNew(RefusalCodeEntry, "entry 0 is genesis and has no call")
			}
			step, problem = StepGenesis(prgrm, spec)
		} else {
			if entry.LogEntryPreviousHash != step.StepHash {
				return steps, refusalNew(RefusalCodeEntry, "entry %d starts from %x, the replay is at %x", index, entry.LogEntryPreviousHash, step.StepHash)
			}
			var call Call
			call, problem = CallParse(entry.LogEntryCall)
			if problem == nil {
				step, problem = StepApply(step.StepState, spec, call)
			}
		}
		if problem != nil {
			return steps, refusalNew(RefusalCodeEntry, "entry %d: %s", index, problem.RefusalMessage)
		}
		if entry.LogEntryPreviousHash != step.StepPreviousHash || entry.LogEntryStateHash != step.StepHash {
			return steps, refusalNew(RefusalCodeEntry, "entry %d says %x to %x, the replay gives %x to %x", index, entry.LogEntryPreviousHash, entry.LogEntryStateHash, step.StepPreviousHash, step.StepHash)
		}
		steps = append(steps, step)
	}
	return steps, nil
}
