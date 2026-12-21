#!/bin/sh
# Scope a commit's Go checks to what the commit changed.
#
# prek calls this as the entry of the go-test and golangci-lint hooks (see
# .pre-commit-config.yaml), passing the staged files its filters matched.
# `test` runs `go test` on the packages those files belong to plus every
# package that imports them (test-only imports count too); `lint` runs
# `golangci-lint run` on the same set, without --fix, so linting never
# rewrites files mid-commit. Anything that can reach beyond that import
# graph falls back to the whole module:
#
#   - go.mod or go.sum (the module graph itself changed)
#   - vendored code (a vendor/ directory)
#   - schema migrations (internal/db/migrations*.go, internal/db/schema.sql)
#   - a file some package embeds with go:embed (patterns come from go list,
#     so new embeds are picked up automatically)
#   - a .go file whose package no longer resolves (a deleted package: its
#     importers may now fail to build)
#   - go list failing (a broken module: `go test ./...` then reports it)
#
# The file list is prek's arguments plus `git diff --cached`: the config's
# global `exclude` keeps test fixtures out of prek's matching, but the tests
# that read those fixtures should still run.
#
# Nothing is lost overall: `prek run --all-files` passes every file, making
# every package affected, so it remains the one whole-suite command to run
# before landing (CI runs it on every push).

set -eu

mode=${1:?usage: go-check-affected.sh (test|lint) [file...]}
case $mode in
test | lint) ;;
*)
	echo "go-check-affected.sh: unknown mode: $mode" >&2
	exit 1
	;;
esac
shift

# Git gives hooks repo-local vars (GIT_DIR, GIT_INDEX_FILE, ...). Clear them
# so temp-repo tests cannot write into the checkout, and so the git command
# below reads the repository's real index rather than the hook's temp one.
for var in $(git rev-parse --local-env-vars 2>/dev/null); do
	unset "$var"
done

staged=$(git diff --cached --name-only --relative 2>/dev/null || true)
filelist=$(printf '%s\n' "$@")

# One line per package: import path, dir, embed patterns, and the import
# sets (build, test, external test), separated by tabs. printf %b turns the
# template's \t into real tabs: go list prints template string escapes
# literally. See REGRESSIONS.md: "awk arrays create on reference, and `i "," j` is not `i, j`".
# -e keeps one broken package from failing the whole listing; if
# the listing does fail, awk sees no packages and any .go file triggers the
# whole-module fallback below.
golistfmt='{{.ImportPath}}\t{{.Dir}}\t{{join .EmbedPatterns " "}}\t{{join .Imports " "}}\t{{join .TestImports " "}}\t{{join .XTestImports " "}}'
# Word splitting is the point: awk prints one package path per line, each a
# single word, and each becomes one positional argument.
# shellcheck disable=SC2046
set -- $(go list -e -f "$(printf '%b' "$golistfmt")" ./... 2>/dev/null |
	awk -v files="$filelist" -v staged="$staged" -v root="$PWD" '
		function esc(s, r) {
			r = s
			gsub(/[\\.^$*+?()[\]|{}]/, "\\\\&", r)
			return r
		}
		# Turn an embed glob into a regex. Go embed patterns match path
		# elements (* never crosses /), except all:-prefixed patterns,
		# which walk every subdirectory and may cross /. Only regex
		# specials are escaped: escaping plain letters makes invalid
		# escapes that gawk reads as classes (\S, \s, ...).
		function globre(p, anydir, r, k, c) {
			r = ""
			for (k = 1; k <= length(p); k++) {
				c = substr(p, k, 1)
				if (c == "*")
					r = r (anydir ? ".*" : "[^/]*")
				else if (c == "?")
					r = r "."
				else if (index("\\.^$(){}[]+|", c))
					r = r "\\" c
				else
					r = r c
			}
			return r
		}
		BEGIN {
			FS = "\t"
			nf = split(files "\n" staged, fl, "\n")
			for (i = 1; i <= nf; i++)
				if (fl[i] != "")
					seen[fl[i]] = 1
		}
		{
			np++
			ip[np] = $1
			dir[np] = $2
			imps[np] = $4 " " $5 " " $6
			ne = split($3, t, " ")
			nemb[np] = ne
			for (j = 1; j <= ne; j++) {
				pat = t[j]
				# sub() returns 1 when the all: prefix was there.
				# Subscripts are i,j pairs: emb[i "," j] would be a
				# different array from emb[i, j] (SUBSEP, not ",").
				# See REGRESSIONS.md: "awk arrays create on reference, and `i "," j` is not `i, j`".
				eall[np, j] = sub(/^all:/, "", pat)
				emb[np, j] = pat
			}
		}
		END {
			for (f in seen) {
				if (f ~ /(^|\/)go\.(mod|sum)$/ || f ~ /(^|\/)vendor\// || f ~ /(^|\/)\.golangci\.yml$/ || f ~ /^internal\/db\/(migrations[^\/]*\.go|schema\.sql)$/)
					full = 1
				if (f ~ /\.go$/) {
					gofile = 1
					d = f
					if (!sub(/\/[^\/]+$/, "", d))
						d = "."
					found = 0
					for (i = 1; i <= np; i++)
						if (dir[i] == (d == "." ? root : root "/" d)) {
							changed[ip[i]] = 1
							found = 1
						}
					if (!found)
						full = 1
				}
				for (i = 1; i <= np; i++)
					for (j = 1; j <= nemb[i]; j++) {
						pat = emb[i, j]
						if (pat == "")
							continue
						if ((root "/" f) ~ ("^" globre(dir[i] "/" pat, eall[i, j]) "$"))
							full = 1
					}
			}
			if (full) {
				print "full"
				exit
			}
			nch = 0
			for (p in changed)
				nch++
			if (nch == 0) {
				# No .go file and nothing embedded changed: nothing
				# for this hook to check (web/, docs/, ...).
				print "skip"
				exit
			}
			for (i = 1; i <= np; i++) {
				# `in`, not a subscript test: referencing changed[ip[i]]
				# would create that element, and the loop below would
				# then see every package as changed.
				# See REGRESSIONS.md: "awk arrays create on reference, and `i "," j` is not `i, j`".
				if (ip[i] in changed) {
					keep[i] = 1
					continue
				}
				s = " " imps[i] " "
				for (p in changed)
					if (index(s, " " p " ") > 0) {
						keep[i] = 1
						break
					}
			}
			print "scoped"
			rootre = esc(root)
			for (i = 1; i <= np; i++)
				if (i in keep) {
					rel = dir[i]
					sub("^" rootre "/", "", rel)
					print(rel == root ? "." : "./" rel)
				}
		}
	')

decision=${1:-}
[ -n "$decision" ] && shift || true

case $decision in
scoped | full) ;;
skip)
	exit 0
	;;
*)
	echo "go-check-affected.sh: internal error, unexpected decision: ${decision:-<none>}" >&2
	exit 1
	;;
esac

if [ "$mode" = lint ]; then
	if [ "$decision" = full ]; then
		set --
	else
		echo "golangci-lint (affected packages): $*"
	fi
	exec golangci-lint run --allow-parallel-runners "$@"
fi
if [ "$decision" = full ]; then
	echo "go test (whole module: go.mod, vendor, migrations, embedded data or a deleted package changed)"
	set -- ./...
else
	echo "go test (affected packages): $*"
fi
exec go test "$@"
