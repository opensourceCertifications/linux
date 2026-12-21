#!/usr/bin/env bash
## gen_docs.sh: generate documentation files from source code comments
## - Emits per-package README.md files under docs/go/<pkg-relative-path>/
## - Deletes anything else under docs/go/ (docs for packages that no longer exist)
## - Requires: gomarkdoc, Go toolchain, git

set -euo pipefail

# Repo root and module root for Go sources
ROOT="$(git rev-parse --show-toplevel)"
MOD_ROOT="$ROOT/go"

cd "$MOD_ROOT"

# Enumerate package directories once so we know exactly what to generate
mapfile -t PKG_DIRS < <(go list -f '{{.Dir}}' ./...)

declare -A GENERATED=()

# Generate docs for each package into docs/go/<rel>/README.md
for abs in "${PKG_DIRS[@]}"; do
	# Path relative to monitor/go (e.g., ".", "shared/library", "breaks")
	rel="${abs#"$PWD"/}"
	# Normalize "." (module root) to empty for nicer output paths
	[[ "$rel" == "$PWD" || "$rel" == "." ]] && rel=""

	outdir="$ROOT/docs/go${rel:+/$rel}"
	outfile="$outdir/README.md"

	mkdir -p "$outdir"

	# Run gomarkdoc for this specific package directory
	# (use a relative package path like ./shared/library, or . for the module root)
	pkg="./${rel:-.}"

	gomarkdoc \
		--output "$outfile" \
		--repository.url 'https://github.com/opensourceCertifications/linux' \
		--repository.default-branch main \
		"$pkg"

	GENERATED["$outfile"]=1
done

# Remove stale docs: every file under docs/go/ that this run did not generate
while IFS= read -r -d '' f; do
	if [[ -z "${GENERATED[$f]:-}" ]]; then
		echo "removing stale doc: ${f#"$ROOT"/}"
		rm -f -- "$f"
	fi
done < <(find "$ROOT/docs/go" -type f -print0)
find "$ROOT/docs/go" -mindepth 1 -type d -empty -delete

# Stage generated files and deletions under docs/go
git add -A -- "$ROOT/docs/go"
