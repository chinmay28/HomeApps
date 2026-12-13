#!/usr/bin/env bash
#
# The one place the app's version number is assembled.
#
# Scheme: vYEAR.MONTH.PATCH — a calendar version taken entirely from the
# commit being built, never from the build clock (the same scheme as
# CountRoster and the other sibling apps):
#
#   - YEAR.MONTH is the month of HEAD's committer date, in UTC (the same
#     reading Go makes of the vcs.time it embeds, so the two can't disagree at
#     a month boundary). The version moves to a new month by itself, with the
#     first commit made in it: there is nothing to bump.
#   - PATCH is `git rev-list --count HEAD`, the repository's commit count, so
#     `v2026.8.42` is the 42nd commit, made in August 2026. The count only
#     grows, which the Android versionCode relies on.
#
# The same commit therefore always builds the same version, which is what lets
# the release workflow refuse a tag that isn't its commit's version. The month
# is not zero-padded; that keeps the string valid semver.
#
# A compiled binary can't ask git, so the Go build is stamped at link time
# with the flags `--ldflags` prints; the Android app gets the version as
# versionName/versionCode. The Makefile, scripts/build-android.sh, the
# installer and the release workflow all call this file, so they can never
# disagree.
#
# Usage:
#   scripts/version.sh            # print e.g. v2026.8.42
#   scripts/version.sh --patch    # print just the commit count (42)
#   scripts/version.sh --ldflags  # the -X flags that stamp the Go binary
#
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." >/dev/null 2>&1 && pwd)"
VERSION_PKG=github.com/chinmay28/homeapps/server/internal/version

# HEAD's committer date as "YEAR MONTH" in UTC, or "0 0" with no git to ask,
# matching the Go binary's unstamped fallback. GNU date reads the timestamp
# with -d, BSD date (a Mac) with -r.
year_month() {
  local ct ym
  ct="$(git -C "$ROOT" log -1 --format=%ct HEAD 2>/dev/null || true)"
  case "$ct" in ''|*[!0-9]*) printf '0 0'; return ;; esac
  ym="$(date -u -d "@$ct" '+%Y %m' 2>/dev/null || date -u -r "$ct" '+%Y %m')"
  # 10# reads "08" as eight rather than as bad octal.
  printf '%s %s' "${ym% *}" "$((10#${ym#* }))"
}

read -r YEAR MONTH <<< "$(year_month)"

# The commit count on HEAD, or 0 when it can't be known — no repo (a tarball,
# or a COPY that skipped .git), no git, or a *shallow* clone.
#
# Shallow is the trap, and it's why this isn't a bare `rev-list`: a clone made
# with `--depth 1` answers `rev-list --count HEAD` with `1`, which is not an
# error and not obviously wrong — it just quietly ships a build calling itself
# `2026.8.1`. Refuse it. Patch 0 is the agreed "unstamped build" marker (it
# matches the Go default), and a version ending in `.0` is visibly a
# non-release rather than a plausible lie — the release workflow won't publish
# one.
#
# Anything building a release therefore needs the full commit graph:
# `fetch-depth: 0` on GitHub Actions, `--filter=blob:none` rather than
# `--depth 1` for a cheap clone that still carries all of it.
commit_count() {
  if ! git -C "$ROOT" rev-parse --git-dir >/dev/null 2>&1; then
    printf '0'
    return
  fi
  if [ "$(git -C "$ROOT" rev-parse --is-shallow-repository 2>/dev/null || echo unknown)" = true ]; then
    echo "version.sh: shallow git clone — the commit count is not the real one," >&2
    echo "            reporting patch 0. Use --filter=blob:none, or fetch --unshallow." >&2
    printf '0'
    return
  fi
  # A failed probe (git older than 2.15) is not proof of shallowness — fall
  # through and let the count itself answer.
  git -C "$ROOT" rev-list --count HEAD 2>/dev/null || printf '0'
}

PATCH="$(commit_count)"

# Must stay byte-identical to version.String() in the Go package, which
# renders the values --ldflags stamps into it.
case "${1:-}" in
  --patch)   printf '%s\n' "$PATCH" ;;
  --ldflags) printf -- '-X %s.Year=%s -X %s.Month=%s -X %s.Patch=%s\n' "$VERSION_PKG" "$YEAR" "$VERSION_PKG" "$MONTH" "$VERSION_PKG" "$PATCH" ;;
  *)         printf 'v%s.%s.%s\n' "$YEAR" "$MONTH" "$PATCH" ;;
esac
