set -e
rzm agent current-user set "Sam Rivera"

# The agent works in a linked worktree, which starts without an index.
here=$PWD; mv "$here" "$here-main"; cd "$here-main"
git worktree add -q -b change "$here"; cd "$here"
