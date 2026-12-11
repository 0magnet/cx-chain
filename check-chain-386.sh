#!/bin/sh
# Checks that a GOARCH=386 cx-chain, whose Go int is 32 bits, publishes the chain
# examples with the step counts and state hashes of the native cx-chain, see
# docs/Chain.md.
# Usage: check-chain-386.sh path/to/cx-chain path/to/cx-chain-386
set -e
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
examples=cx-chain.examples
"$1" spec >"$dir/spec"
"$1" key | awk '/^secret_key/ { print $2 }' >"$dir/secret"
for program in counter genetic slices contract bank; do
	source="$examples/$program.cx"
	if [ -d "$examples/$program" ]; then
		source="$examples/$program"
	fi
	for cx in "$1" "$2"; do
		"$cx" publish --spec "$dir/spec" --calls "$examples/$program.calls" --secret-key "$dir/secret" -o "$dir/$program.log" "$source" >"$dir/$program.$(basename "$cx")"
	done
	diff "$dir/$program.$(basename "$1")" "$dir/$program.$(basename "$2")"
	echo "$program: native and 386 agree, steps $(awk '/^[0-9]+ [0-9]+ [0-9a-f]+$/ { printf "%s ", $2 }' "$dir/$program.$(basename "$2")")"
done
