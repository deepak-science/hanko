#!/usr/bin/env bash

# Refuse AI attribution lines in commit messages and PR descriptions.

set -euo pipefail

usage() {
	cat <<-EOF
		Usage: $(basename "${BASH_SOURCE[0]}") <mode> [args]

		Modes:
		commits <range>   Check every commit message in a git revision range (e.g. origin/master..HEAD).
		body [file]       Check a PR description read from file, or stdin if omitted.
		self-test         Run the built-in good/bad samples and an end-to-end throwaway-repo test.

		Refused (case-insensitive, per line): a Co-Authored-By trailer naming Claude or Anthropic,
		a Claude-Session: trailer, "Generated with Claude Code" (plain or as a markdown link),
		and claude.ai/code links. Ordinary mentions of Claude are fine.
		Exits 1 if any line is refused, naming the commit SHA (in commits mode) and the line.
	EOF
}

PATTERNS=(
	'^[[:space:]]*co-authored-by:.*(claude|anthropic)'
	'^[[:space:]]*claude-session:'
	'generated with \[?claude code'
	'claude\.ai/code'
)

# Print the offending lines of stdin, each prefixed with $1; return 1 if there were any.
scan() {
	local prefix=$1 line pat found=0
	while IFS= read -r line || [[ -n $line ]]; do
		line=${line%$'\r'}
		for pat in "${PATTERNS[@]}"; do
			if grep -qiE -- "$pat" <<<"$line"; then
				printf '%s%s\n' "$prefix" "$line"
				found=1
				break
			fi
		done
	done
	return "$found"
}

check_commits() {
	local range=$1 sha bad=0
	local -a shas
	# Merge commits are checked too: they can carry the same trailers.
	mapfile -t shas < <(git rev-list "$range")
	for sha in "${shas[@]}"; do
		git log -1 --format=%B "$sha" | scan "commit $sha: " || bad=1
	done
	if ((bad)); then
		echo "error: AI attribution lines found in commit messages; reword those commits." >&2
		return 1
	fi
	echo "ok: ${#shas[@]} commit(s) in $range carry no AI attribution lines."
}

check_body() {
	if ! scan "PR description: " <"${1:-/dev/stdin}"; then
		echo "error: AI attribution lines found in the PR description; edit it to remove them." >&2
		return 1
	fi
	echo "ok: PR description carries no AI attribution lines."
}

self_test() {
	local fail=0 s
	local -a good=(
		'Fix the parser so Claude-written YAML round-trips.'
		'Co-Authored-By: Alice Example <alice@example.com>'
		'Reviewed with Claude; see claude.ai for details.'
		'Generated with hanko'
		'Refs: https://claude.ai/chat'
		'Note: claude-session handling lives in cmd/.'
	)
	local -a bad=(
		'Co-Authored-By: Claude Opus <noreply@anthropic.com>'
		'co-authored-by: Someone <bot@Anthropic.com>'
		'   Co-authored-by: CLAUDE'
		'Claude-Session: abc123'
		'🤖 Generated with Claude Code'
		'🤖 Generated with [Claude Code](https://claude.com/claude-code)'
		'GENERATED WITH CLAUDE CODE'
		'Session: https://claude.ai/code/session_01abc'
	)
	for s in "${good[@]}"; do
		if ! scan "" <<<"$s" >/dev/null; then
			echo "FAIL: good sample refused: $s" >&2
			fail=1
		fi
	done
	for s in "${bad[@]}"; do
		if scan "" <<<"$s" >/dev/null; then
			echo "FAIL: bad sample accepted: $s" >&2
			fail=1
		fi
	done

	# End to end: a throwaway repo with one clean and one attributed commit.
	local tmp out base clean dirty merge
	tmp=$(mktemp -d)
	# shellcheck disable=SC2064 # expand $tmp now
	trap "rm -rf '$tmp'" RETURN
	git() { command git -C "$tmp" -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false "$@"; }
	git init -q
	git commit -q --allow-empty -m base
	base=$(git rev-parse HEAD)
	git commit -q --allow-empty -m "Mention Claude in passing"
	clean=$(git rev-parse HEAD)
	git commit -q --allow-empty -m "Add thing" -m "${bad[0]}"
	dirty=$(git rev-parse HEAD)
	# A clean side branch merged back with an attributed merge message.
	git checkout -q -b side "$base"
	git commit -q --allow-empty -m "Side change"
	git checkout -q --detach "$clean"
	git merge -q --no-ff side -m "Merge side" -m "${bad[0]}"
	merge=$(git rev-parse HEAD)
	unset -f git
	if ! (cd "$tmp" && check_commits "$base..$clean") >/dev/null; then
		echo "FAIL: e2e clean range refused" >&2
		fail=1
	fi
	if out=$(cd "$tmp" && check_commits "$base..$dirty" 2>/dev/null); then
		echo "FAIL: e2e attributed range accepted" >&2
		fail=1
	elif [[ $out != *"commit $dirty: ${bad[0]}"* ]]; then
		echo "FAIL: e2e output does not name the commit and line: $out" >&2
		fail=1
	fi
	if out=$(cd "$tmp" && check_commits "$base..$merge" 2>/dev/null); then
		echo "FAIL: e2e attributed merge commit accepted" >&2
		fail=1
	elif [[ $out != *"commit $merge: ${bad[0]}"* ]]; then
		echo "FAIL: e2e output does not name the merge commit and line: $out" >&2
		fail=1
	fi
	if printf '%s\n' "Summary" "${bad[5]}" | check_body >/dev/null 2>&1; then
		echo "FAIL: e2e attributed body accepted" >&2
		fail=1
	fi
	if ! printf '%s\n' "Summary mentioning Claude" | check_body >/dev/null; then
		echo "FAIL: e2e clean body refused" >&2
		fail=1
	fi

	if ((fail)); then
		echo "self-test failed" >&2
		return 1
	fi
	echo "self-test passed (${#good[@]} good, ${#bad[@]} bad samples, e2e)"
}

case "${1:-}" in
commits)
	[[ $# -eq 2 ]] || {
		usage >&2
		exit 2
	}
	check_commits "$2"
	;;
body) check_body "${2:-}" ;;
self-test) self_test ;;
-h | --help) usage ;;
*)
	usage >&2
	exit 2
	;;
esac
