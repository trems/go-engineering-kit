---
name: gek-discovery
description: Coordinate an experimental search for misplaced decisions across one Go module when no review target is known. Requires the GEK maintainer checkout and independent review contexts. Use gek-modularity directly for a known package or a general snapshot review.
---

# Discover review targets

Keep the target read-only. Use a pinned snapshot and authorized review
environments. An inventory reveals package paths and call structure.

## Prepare one scope

Set `module` to the snapshot root and `work` to a fresh private directory
outside it, both absolute. From the kit checkout with a warm Go cache,
build once. Skip this step if the same binary is already supplied there.

```sh
( set -euC
  umask 077
  test -d "${work:?}" && test ! -e "$work/discover" && test ! -L "$work/discover" || exit 1
  GOPROXY=off go build -o "$work/discover" ./tests/behavioralreview/cmd/discover
)
```

Record the revision and exact flags. Standard generated Go files are
skipped by default. Keep hand-written tests. Add agreed options after
`-dir "$module"` in **both** commands, e.g. `-exclude 'internal/legacy/**'`.
Use `-include-generated` or experimental `-return-fields` only when requested.
Stop on any command failure. Save stderr and discard incomplete output.

```sh
( set -euC
  umask 077
  "${work:?}/discover" -dir "${module:?}" > "$work/inventory.txt"
)
```

## Isolate selection from diagnosis

1. Save the inventory digest. Give a fresh selector only `inventory.txt`
   in an isolated directory. Ask it to follow the prompt at the end. Allow search
   within that file only. Record partial coverage for large inventories.
   Save the raw reply as `$work/response.txt`.
2. Restore the same paths and flags. Restart on snapshot changes, even
   when the digest is unchanged. It covers only the outline.

   ```sh
   ( set -euC
     umask 077
     "${work:?}/discover" -dir "${module:?}" -selection "$work/response.txt" > "$work/tasks.json"
   )
   ```

   Exit 2 means invalid input or setup failure. Distinguish them using
   stderr. Never repair IDs from prose. On success decode the JSON array.
   An empty array means no package was selected and gives no assurance
   about the code.
3. For each string, give a separate fresh reviewer just that task, the
   scoped sources and a standalone copy of
   [gek-modularity](../../../../templates/skills/gek-modularity/SKILL.md).
   Inventory filters alone cannot restrict file access. Omit excluded
   files from the review copy and record missing callers as gaps. Keep
   the kit checkout, work directory, selector rationale, other targets,
   prior reports and answer keys outside its context.

If independent contexts are unavailable, return the materials at that
handoff and mark the remaining steps pending.

## Reconcile

Freeze raw responses before comparing them. Check each proposed finding
against actual callers, the decision owner, a concrete change or failure
and counterevidence. Separate confirmed risks, unsupported claims and
open contract questions. Merge duplicates by decision, owner and consequence,
even across different package paths. Preserve evidence and test suggestions.
Report the selected paths, coverage gaps, failures, actual calls and distinct
confirmed findings. A selection alone earns no diagnosis credit.
