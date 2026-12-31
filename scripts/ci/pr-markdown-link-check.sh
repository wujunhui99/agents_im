#!/usr/bin/env bash
# Lightweight Markdown link check for pull requests: only check files that
# changed in this PR, so pre-existing dead links elsewhere do not block it.
set -euo pipefail

mapfile -t md_files < <(node -e '
const fs = require("fs");
const raw = process.env.CI_PIPELINE_FILES || "";
let files = [];
try {
  const parsed = JSON.parse(raw);
  if (Array.isArray(parsed)) files = parsed;
} catch {}
for (const file of files) {
  if (typeof file !== "string" || !file.endsWith(".md")) continue;
  if (file.startsWith("docs/references/")) continue;
  try { fs.accessSync(file); } catch { continue; }
  console.log(file);
}
')

if ((${#md_files[@]} == 0)); then
  echo "No changed Markdown files to check"
  exit 0
fi

npx --yes markdown-link-check@3.13.7 --config .github/markdown-link-check.json "${md_files[@]}"
