#!/usr/bin/env bash
# Adds a plain-language summary to the breaking changes of the release notes.
#
#   release-notes-bc.sh extract < notes          prints the breaking changes section, empty if none
#   release-notes-bc.sh insert <summary> < notes prints the notes with the summary closing that section
#
# insert replaces a summary from an earlier run and drops headings from the
# summary, so it cannot open a section of its own.
#
# Run `release-notes-bc.sh --self-test` to exercise the logic.

set -euo pipefail

SECTION='^### Breaking Changes'
TITLE='#### What it means for you'

extract() {
	awk -v section="$SECTION" -v title="$TITLE" '
		/^### / { bc = ($0 ~ section) }
		$0 == title { bc = 0 }
		bc
	'
}

insert() {
	local summary=$1

	if ! grep -q '[^[:space:]]' "$summary"; then
		echo "::error::empty summary" >&2
		return 1
	fi

	awk -v section="$SECTION" -v title="$TITLE" -v summary="$summary" '
		function flush(   line) {
			if (!bc) return
			print title "\n"
			while ((getline line < summary) > 0) {
				sub(/^#+ */, "", line)
				print line
			}
			print ""
			bc = 0
		}
		/^### / { flush(); skip = 0; bc = ($0 ~ section) }
		$0 == title { skip = 1 }
		!skip
		END { flush() }
	'
}

self_test() {
	dir=$(mktemp -d)
	trap 'rm -rf "$dir"' EXIT

	printf '%s\n' '## Changelog' '### Breaking Changes 🚨' '* a (BC)' '### New Features 💫' '* b' > "$dir/notes"
	printf '%s\n' 'Check a.' '### sneaky' > "$dir/summary"
	printf '%s\n' '## Changelog' '### Breaking Changes 🚨' '* a (BC)' "$TITLE" '' 'Check a.' 'sneaky' '' '### New Features 💫' '* b' > "$dir/want"

	failed=0
	expect() { # expect <name> <got> <want>
		if [[ $2 != "$3" ]]; then
			echo "FAIL: $1 -> $2" >&2
			failed=1
		fi
	}

	bc=$(printf '%s\n' '### Breaking Changes 🚨' '* a (BC)')
	expect extract "$(extract < "$dir/notes")" "$bc"
	expect "extract without section" "$(printf '## Changelog\n### Bug Fixes\n* c\n' | extract)" ""

	insert "$dir/summary" < "$dir/notes" > "$dir/got"
	expect insert "$(cat "$dir/got")" "$(cat "$dir/want")"
	expect "extract after insert" "$(extract < "$dir/got")" "$bc"
	expect "insert twice" "$(insert "$dir/summary" < "$dir/got")" "$(cat "$dir/want")"
	expect "insert at end" "$(printf '### Breaking Changes\n* a\n' | insert "$dir/summary" | tail -n +3 | head -1)" "$TITLE"

	: > "$dir/empty"
	if insert "$dir/empty" < "$dir/notes" > /dev/null 2>&1; then
		echo "FAIL: empty summary accepted" >&2
		failed=1
	fi

	[[ $failed == 0 ]] && echo "self-test ok"
	return $failed
}

case ${1:-} in
	extract) extract ;;
	insert) insert "${2:?usage: release-notes-bc.sh insert <summary>}" ;;
	--self-test) self_test ;;
	*)
		echo "usage: release-notes-bc.sh extract | insert <summary> | --self-test" >&2
		exit 1
		;;
esac
