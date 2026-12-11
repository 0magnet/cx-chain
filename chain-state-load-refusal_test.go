package main

import "testing"

// A chain state that does not load is refused with the text of what is
// wrong, the section it is in and the manager it names.
func TestFunctionalChainStateLoadRefusalText(t *testing.T) {
	spec := chainSpecDefault()
	genesis, _ := chainTestGenesis(t, spec, "counter.cx")
	state := genesis.StepState
	for _, testCase := range []struct {
		name   string
		damage func(state []byte) []byte
		want   string
	}{
		{"truncated", func(state []byte) []byte { return state[:len(state)/2] }, "the state does not load: serialized program is truncated"},
		{"magic", func(state []byte) []byte { state[0] ^= 1; return state }, "the state does not load: not a serialized CX program"},
		{"strings section truncated", func(state []byte) []byte { state[200] = 1; return state }, "the state does not load: strings section: serialized program is truncated"},
		{"string Gid", func(state []byte) []byte { state[635] = 0xff; return state }, "the state does not load: strings section: serialized program is malformed: string Gid -0xf00000100000040"},
		{"function manager counts", func(state []byte) []byte { state[1156] = 3; return state }, "the state does not load: functions section: serialized program is malformed: CXFunctionMng has Cap 2048, Next 8, Len 3, 0 free and 0 retired slots"},
		{"function manager live slots", func(state []byte) []byte { state[1511] = 0; return state }, "the state does not load: functions section: serialized program is malformed: CXFunctionMng has 7 live slots, Len 8"},
	} {
		damaged := testCase.damage(append([]byte(nil), state...))
		refusal := chainTestApplyRefusal(t, spec, damaged, "bc.incCounter")
		if string(refusal.RefusalDescriptionText) != testCase.want {
			t.Errorf("%s: refused with %q, want %q", testCase.name, refusal.RefusalDescriptionText, testCase.want)
		}
	}
}
