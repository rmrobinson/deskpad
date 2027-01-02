#!/usr/bin/env bash
# Fails if agent memory, local agent config, or env files are tracked by git.
# .gitignore alone doesn't stop `git add -f` or files tracked before the rule.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

tracked="$(git ls-files -- \
  ':(top,glob)memory/**' \
  ':(top,glob)**/MEMORY.md' \
  ':(top,glob)**/CLAUDE.local.md' \
  ':(top,glob)**/.claude/**' \
  ':(top,glob)**/.env')"

if [ -n "$tracked" ]; then
  echo "These files must not be committed (use 'git rm --cached <file>'):" >&2
  echo "$tracked" >&2
  exit 1
fi
