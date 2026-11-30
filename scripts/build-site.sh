#!/usr/bin/env bash
# Builds the GitHub Pages site into dist/site: the landing page from site/, and
# the design mockup as its live demo under demo/. The mockup is copied on every
# build, never committed twice, so the demo can't fall behind the design.
set -euo pipefail

cd "$(dirname "$0")/.."
out=dist/site
mockup=docs/design/fh-mockup.html

rm -rf "$out"
mkdir -p "$out/demo"

cp site/index.html "$out/"
cp web/public/favicon.svg web/public/favicon-waiting.svg "$out/"

# The mockup links the app's favicons relative to docs/design/. In the site
# they sit one folder above demo/.
sed 's|\.\./\.\./web/public/|../|g' "$mockup" > "$out/demo/index.html"

# A new relative link in the mockup would be a broken link on the site. Fail
# here so the author adds the file to this script.
if grep -n '\.\./\.\./' "$out/demo/index.html"; then
  echo "build-site: $mockup links a file outside the site (lines above); copy it in scripts/build-site.sh" >&2
  exit 1
fi

# Pages runs Jekyll on a site without this file; ours is plain HTML.
touch "$out/.nojekyll"

echo "built $out"
