#!/bin/sh
# Runs the two node proof of docs/Chain.md across hosts. The native cx
# publishes a log for each chain example, cx.wasm under Node replays it and
# must print the same, and a log with one call changed is refused.
# Usage: check-chain-wasm.sh path/to/cx path/to/cx.wasm
set -e
cx=$1
wasm="node $(go env GOROOT)/lib/wasm/wasm_exec_node.js $2"
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
examples=tests/examples/chain
"$cx" chain spec >"$dir/spec"
"$cx" chain key >"$dir/key"
awk '/^secret_key/ { print $2 }' "$dir/key" >"$dir/secret"
key=$(awk '/^public_key/ { print $2 }' "$dir/key")
for program in counter genetic slices contract; do
	"$cx" chain publish --spec "$dir/spec" --calls "$examples/$program.calls" --secret-key "$dir/secret" -o "$dir/$program.log" "$examples/$program.cx" >"$dir/$program.native"
	$wasm chain replay --spec "$dir/spec" --log "$dir/$program.log" --public-key "$key" "$examples/$program.cx" >"$dir/$program.wasm"
	diff "$dir/$program.native" "$dir/$program.wasm"
	echo "$program: native and cx.wasm agree, final state $(tail -n 1 "$dir/$program.wasm")"
done
sed 's/ bc.addCounter "10"$/ bc.addCounter "11"/' "$dir/counter.log" >"$dir/tampered.log"
if $wasm chain replay --spec "$dir/spec" --log "$dir/tampered.log" --public-key "$key" "$examples/counter.cx" >/dev/null 2>"$dir/tampered.err"; then
	echo "cx.wasm replayed a tampered counter log"
	exit 1
fi
echo "tampered counter log: $(cat "$dir/tampered.err")"
