#!/usr/bin/env bash
# Export the tracked tree without internal process documents.
#
# Usage:
#   scripts/export-public.sh <empty-destination-directory>
#
# The destination must be outside this repository. Only files in HEAD are exported; commit your
# changes first.
set -euo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
dest=${1:-}

if [ -z "$dest" ]; then
    echo "usage: $0 <empty-destination-directory>" >&2
    exit 2
fi

mkdir -p "$dest"
dest_abs=$(cd "$dest" && pwd -P)

case "$dest_abs/" in
    "$repo_root"/*)
        echo "error: destination must be outside the repository: $dest_abs" >&2
        exit 1
        ;;
esac

if [ -n "$(ls -A "$dest_abs")" ]; then
    echo "error: destination must be empty: $dest_abs" >&2
    exit 1
fi

if ! git -C "$repo_root" rev-parse --verify HEAD >/dev/null 2>&1; then
    echo "error: repository has no commits yet" >&2
    exit 1
fi

if [ -n "$(git -C "$repo_root" status --porcelain)" ]; then
    echo "warning: working tree has uncommitted changes; exporting HEAD only" >&2
fi

git -C "$repo_root" archive --format=tar HEAD | tar -x -C "$dest_abs"

# git archive keeps directory entries whose contents were all excluded; drop empty directories.
find "$dest_abs" -mindepth 1 -depth -type d -empty -delete

echo "Public tree exported to $dest_abs"
echo "Verify it before publishing:"
echo "  find \"$dest_abs\" -maxdepth 2 -type f | sort"
