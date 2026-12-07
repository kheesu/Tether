#!/usr/bin/env bash
# Publishes docs/wiki/*.md and docs/assets/ to the GitHub wiki, which is a separate git repo.
# GitHub wiki links pages by name, so ".md" is dropped from page links.
set -euo pipefail
root=$(git rev-parse --show-toplevel)
remote=${WIKI_REMOTE:-https://github.com/kheesu/Tether.wiki.git}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git clone -q --depth 1 "$remote" "$tmp"
find "$tmp" -maxdepth 1 -name '*.md' -delete
rm -rf "$tmp/assets"
cp -R "$root/docs/assets" "$tmp/assets"
# Pages link images as ../assets/ in the repo; the wiki keeps them in assets/.
for f in "$root"/docs/wiki/*.md; do
	sed -E -e 's/\]\(([A-Za-z0-9_-]+)\.md(#[^)]*)?\)/](\1\2)/g' \
		-e 's#(\]\(|src="|srcset=")\.\./assets/#\1assets/#g' "$f" >"$tmp/$(basename "$f")"
done
git -C "$tmp" add -A
if git -C "$tmp" diff --cached --quiet; then
	echo "wiki 已是最新"
	exit 0
fi
git -C "$tmp" commit -qm "Sync from $(git -C "$root" rev-parse --short HEAD)"
git -C "$tmp" push -q origin HEAD
echo "已推送到 $remote"
