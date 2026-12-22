## pkg/vault/ignore

Unified gitignore-style pattern matching for vault file exclusion.

- **Entry point**: `LoadUnifiedMatcher(root, userPatterns)`; `LoadMatcherWithRhizomeLines` takes `.rhizome/ignore` lines a caller has not written yet, such as a first run's plan.
- **Bounded reads**. `LoadUnifiedMatcherWithReader` lets Desktop preview apply the same read limits to root rules and nested `.gitignore` files.
- **Change checks**: `ReadLines` reads one ignore file exactly as the matchers do, so note discovery can tell whether its rules changed.
- **Rule listing**: `Matcher.Rules` lists every rule by layer in evaluation order. Nested `.gitignore` files come from one walk that prunes hidden and ignored directories, as discovery does, so a `.gitignore` that never applies is not listed.
- **Layers**: `.gitignore` files root to leaf, then `.rhizome/ignore` (legacy `.obsidianignore`), then config excludes. `DefaultIgnorePatterns` applies only while `.rhizome/ignore` has no rules; `rzm init` writes it into the file, so the ignore files are the complete list.
- **Key invariant**: all visibility filtering uses this; go-git matcher; last rule wins; ancestor dirs checked too. Exact-case `CONTEXT.md` is system context: callers omit ordinary note-selection excludes for it, while the resulting Git/Rhizome matcher and built-in infrastructure directories remain authoritative.

### Deep docs

- [[Ignore + exclude rules]]
