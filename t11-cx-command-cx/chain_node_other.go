//go:build js || wasip1 || tinygo

package main

// chainNodeCommandRun refuses the commands of a node on a fiber chain,
// which need a native host, see docs/ChainOnSkycoin.md.
func chainNodeCommandRun(command string, _ chainOptions) int {
	return chainFail(command + " needs a native cx, not js/wasm, wasip1 or TinyGo")
}
