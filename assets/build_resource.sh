#!/usr/bin/env bash
# Builds rsrc_windows_amd64.syso (icon and file properties) for a version.
# Usage: assets/build_resource.sh [vX.Y.Z]
set -euo pipefail
cd "$(dirname "$0")"

version="${1:-dev}"
version="${version#v}"
numbers="0,0,0,0"
if [[ "$version" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
  numbers="${BASH_REMATCH[1]},${BASH_REMATCH[2]},${BASH_REMATCH[3]},0"
fi

windres="$(command -v x86_64-w64-mingw32-windres || command -v windres)"
sed "s/@NUMBERS@/$numbers/g; s/@VERSION@/$version/g" app.rc.in > app.rc
trap 'rm -f app.rc' EXIT
"$windres" --preprocessor=cat --target=pe-x86-64 app.rc -O coff -o ../rsrc_windows_amd64.syso
