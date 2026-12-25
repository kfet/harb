#!/bin/sh
# Fail if a tracked file names private infrastructure.
#
# Tailnet names are matched generically. Specific names come from an
# extended regex in $INFRA_DENYLIST (a CI secret), or locally from
# ${XDG_CONFIG_HOME:-~/.config}/harb/infra-denylist, so that this public
# script does not itself list them. Only file:line is printed, because
# CI logs are public too.
set -eu
cd "$(git rev-parse --show-toplevel)"

pat='tail[0-9a-f]{5,}\.ts\.net|tail[0-9]+[a-f][0-9a-f]*'
file="${XDG_CONFIG_HOME:-$HOME/.config}/harb/infra-denylist"
extra="${INFRA_DENYLIST:-}"
if [ -z "$extra" ] && [ -f "$file" ]; then
	extra=$(cat "$file")
fi
if [ -n "$extra" ]; then
	pat="$pat|$extra"
else
	echo "check-infra: no denylist configured; generic check only" >&2
fi

rc=0
hits=$(git grep -IniE -e "$pat" -- .) || rc=$?
case $rc in
0)
	echo "check-infra: private infrastructure named at:" >&2
	printf '%s\n' "$hits" | cut -d: -f1,2 >&2
	exit 1
	;;
1) exit 0 ;;
*)
	echo "check-infra: git grep failed (bad denylist regex?)" >&2
	exit 2
	;;
esac
