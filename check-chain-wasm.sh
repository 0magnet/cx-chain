#!/bin/sh
# Runs the two node proof of docs/Chain.md across hosts. The native cx-chain
# publishes a log for each chain example, cx-chain.wasm under Node replays it and
# must print the same, and a log with one call or one step count changed is
# refused. A call that never ends stops at the step limit on cx-chain.wasm with the
# state unchanged, and the next call gives the state of the native cx-chain.
# Usage: check-chain-wasm.sh path/to/cx-chain path/to/cx-chain.wasm
set -e
cx=$1
wasm="node $(go env GOROOT)/lib/wasm/wasm_exec_node.js $2"
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
examples=cx-chain.examples
"$cx" spec >"$dir/spec"
"$cx" key >"$dir/key"
awk '/^secret_key/ { print $2 }' "$dir/key" >"$dir/secret"
key=$(awk '/^public_key/ { print $2 }' "$dir/key")
for program in counter genetic slices contract bank; do
	source="$examples/$program.cx"
	if [ -d "$examples/$program" ]; then
		source="$examples/$program"
	fi
	"$cx" publish --spec "$dir/spec" --calls "$examples/$program.calls" --secret-key "$dir/secret" -o "$dir/$program.log" "$source" >"$dir/$program.native"
	$wasm replay --spec "$dir/spec" --log "$dir/$program.log" --public-key "$key" "$source" >"$dir/$program.wasm"
	diff "$dir/$program.native" "$dir/$program.wasm"
	echo "$program: native and cx-chain.wasm agree, last step and state $(tail -n 1 "$dir/$program.wasm")"
done
sed 's/ bc.addCounter "10"$/ bc.addCounter "11"/' "$dir/counter.log" >"$dir/tampered.log"
if $wasm replay --spec "$dir/spec" --log "$dir/tampered.log" --public-key "$key" "$examples/counter.cx" >/dev/null 2>"$dir/tampered.err"; then
	echo "cx-chain.wasm replayed a tampered counter log"
	exit 1
fi
echo "tampered counter log: $(cat "$dir/tampered.err")"
sed 's/ ledger.credit "carol" "5"$/ ledger.credit "carol" "6"/' "$dir/bank.log" >"$dir/bank-tampered.log"
if $wasm replay --spec "$dir/spec" --log "$dir/bank-tampered.log" --public-key "$key" "$examples/bank" >/dev/null 2>"$dir/bank-tampered.err"; then
	echo "cx-chain.wasm replayed a tampered bank log"
	exit 1
fi
echo "tampered bank log: $(cat "$dir/bank-tampered.err")"
awk '$1 == 2 && NF >= 5 { $4 = $4 + 1 } { print }' "$dir/counter.log" >"$dir/steps.log"
if $wasm replay --spec "$dir/spec" --log "$dir/steps.log" --public-key "$key" "$examples/counter.cx" >/dev/null 2>"$dir/steps.err"; then
	echo "cx-chain.wasm replayed a counter log with a changed step count"
	exit 1
fi
echo "changed step count: $(cat "$dir/steps.err")"
"$cx" genesis --spec "$dir/spec" -o "$dir/loop.state" "$examples/loop.cx" >/dev/null
cp "$dir/loop.state" "$dir/loop.before"
if $wasm apply --spec "$dir/spec" --state "$dir/loop.state" --call bc.spin >/dev/null 2>"$dir/spin.err"; then
	echo "cx-chain.wasm ran bc.spin to an end"
	exit 1
fi
grep -q "reached the step limit" "$dir/spin.err"
cmp "$dir/loop.state" "$dir/loop.before"
echo "bc.spin on cx-chain.wasm: $(tail -n 1 "$dir/spin.err"), state unchanged"
$wasm apply --spec "$dir/spec" --state "$dir/loop.state" -o "$dir/loop.wasm" --call bc.count 3 >"$dir/count.wasm"
"$cx" apply --spec "$dir/spec" --state "$dir/loop.before" -o "$dir/loop.native" --call bc.count 3 >"$dir/count.native"
diff "$dir/count.native" "$dir/count.wasm"
echo "bc.count 3 after it: native and cx-chain.wasm agree, state $(tail -n 1 "$dir/count.wasm")"
