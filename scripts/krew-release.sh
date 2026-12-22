#!/usr/bin/env bash
# Opens the krew-index PR for a released version of kubectl-cost, as you.
#
#   scripts/krew-release.sh <tag>            open the PR
#   scripts/krew-release.sh --dry-run <tag>  only print the krew manifest
#
# It forks krew-index to your GitHub account if needed, pushes a branch there,
# and opens the PR. It uses your `gh` login (run `gh auth login` first) and
# needs no other files, so it also runs straight from a download. The GitHub
# release for <tag> must exist, as its archives are downloaded for checksums.
set -euo pipefail

PLUGIN=cost
REPO=kubecost/kubectl-cost
INDEX=kubernetes-sigs/krew-index

die() {
	echo "error: $*" >&2
	exit 1
}

usage() {
	die "usage: krew-release.sh [--dry-run] <tag>"
}

need() {
	local tool
	for tool in "$@"; do
		command -v "$tool" >/dev/null || die "$tool is required"
	done
}

sha256() {
	if command -v sha256sum >/dev/null; then
		sha256sum "$1" | cut -d' ' -f1
	else
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

download() {
	echo "downloading $1" >&2
	curl -fsSL --retry 3 -o "$2" "$1" || die "could not download $1"
}

# render fills in the release's .krew.yaml, replacing {{ .TagName }} and
# {{ addURIAndSha "<url>" .TagName }}.
render() {
	local tag=$1 line indent url sum
	local re='^( *)\{\{ addURIAndSha "([^"]+)" \.TagName \}\}$'
	download "https://raw.githubusercontent.com/$REPO/$tag/.krew.yaml" "$TMP/template"
	while IFS= read -r line || [[ -n $line ]]; do
		line=${line//'{{ .TagName }}'/$tag}
		if [[ $line =~ $re ]]; then
			indent=${BASH_REMATCH[1]}
			url=${BASH_REMATCH[2]}
			download "$url" "$TMP/archive"
			sum=$(sha256 "$TMP/archive")
			printf '%suri: %s\n%ssha256: %s\n' "$indent" "$url" "$indent" "$sum"
		elif [[ $line == *'{{'* ]]; then
			die "unsupported template syntax in .krew.yaml: $line"
		else
			printf '%s\n' "$line"
		fi
	done <"$TMP/template"
}

open_pr() {
	local tag=$1 user branch title
	user=$(gh api user --jq .login) || die "log in first with: gh auth login"
	branch=$PLUGIN-$tag
	title="release new version $tag of $PLUGIN"
	render "$tag" >"$TMP/manifest.yaml"

	gh repo fork "$INDEX" --clone=false
	# No background maintenance, as it races with deleting the temporary clone.
	git clone --quiet --filter=blob:none --config maintenance.auto=false --config gc.auto=0 \
		"https://github.com/$INDEX.git" "$TMP/index"
	cd "$TMP/index"
	git switch --quiet -c "$branch"
	cp "$TMP/manifest.yaml" "plugins/$PLUGIN.yaml"
	git diff --quiet && die "krew-index already has this manifest for $tag"
	git --no-pager diff
	git commit --quiet -m "$title" -- "plugins/$PLUGIN.yaml"
	git -c credential.helper= -c credential.helper='!gh auth git-credential' \
		push --quiet "https://github.com/$user/${INDEX#*/}.git" "$branch"
	gh pr create -R "$INDEX" --head "$user:$branch" --title "$title" \
		--body "Updates \`$PLUGIN\` to [$tag](https://github.com/$REPO/releases/tag/$tag)."
}

DRY_RUN=
if [[ ${1:-} == --dry-run ]]; then
	DRY_RUN=1
	shift
fi
[[ $# -eq 1 ]] || usage
[[ $1 =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "tag must look like v1.2.3 (pre-releases do not go to krew), got: $1"

need curl
[[ -n $DRY_RUN ]] || need gh git
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

if [[ -n $DRY_RUN ]]; then
	render "$1"
else
	open_pr "$1"
fi
