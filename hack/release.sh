#!/usr/bin/env bash

# Release helper for Omni CD, adapted from the kres-generated hack/release.sh
# of the Sidero Labs projects so release PRs look the same everywhere.
#
#   ./hack/release.sh prepare v0.7.2   branch, version bump, changelog, commit
#   ./hack/release.sh pr v0.7.2        push the branch and open the release PR
#
# Merging the release PR (a release/* branch) publishes the release: see
# .github/workflows/build.yaml.

set -e

RELEASE_TOOL_IMAGE="ghcr.io/siderolabs/release-tool:latest"
REMOTE="${REMOTE:-origin}"
MAIN_BRANCH="${MAIN_BRANCH:-main}"
CHART="deploy/helm/omni-cd/Chart.yaml"

# In a git worktree, .git is a file pointing into the main checkout, so the repository has to be mounted separately.
function git_common_dir_mount {
  local git_dir

  git_dir=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null || true)

  case "${git_dir}" in
    ""|"${PWD}"|"${PWD}"/*) ;;
    *) echo "-v ${git_dir}:${git_dir}:ro" ;;
  esac
}

function release-tool {
  docker pull "${RELEASE_TOOL_IMAGE}" >/dev/null
  # shellcheck disable=SC2046
  docker run --rm -w /src -v "${PWD}":/src:ro $(git_common_dir_mount) "${RELEASE_TOOL_IMAGE}" -l -d -n -t "${1}" ./hack/release.toml
}

function require_tag {
  if [[ ! "${1}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo 1>&2 "Tag '${1}' is not v<MAJOR>.<MINOR>.<PATCH>"
    exit 1
  fi
}

# Prints the latest release before <tag>, from the tags on the remote (local
# tags may be stale). release-tool needs it in release.toml: the workflow
# creates lightweight tags, which it does not find on its own.
function previous_tag {
  { git ls-remote --tags --refs "${REMOTE}" 'v*' | sed 's#.*refs/tags/##' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$'; echo "${1}"; } \
    | sort -uV | grep -B1 -x "${1}" | grep -vx "${1}" || true
}

function changelog {
  if [ "$#" -eq 1 ]; then
    touch CHANGELOG.md
    (release-tool "${1}"; echo; cat CHANGELOG.md) > CHANGELOG.md- && mv CHANGELOG.md- CHANGELOG.md
  else
    echo 1>&2 "Usage: $0 changelog <tag>"
    exit 1
  fi
}

function release-notes {
  if [ "$#" -ne 2 ]; then
    echo 1>&2 "Usage: $0 release-notes <file> <tag>"
    exit 1
  fi

  release-tool "${2}" > "${1}"
}

# Writes the version to hack/VERSION and the Helm chart (version and appVersion).
function bump {
  if [ "$#" -ne 1 ]; then
    echo 1>&2 "Usage: $0 bump <tag>"
    exit 1
  fi

  require_tag "${1}"
  echo "${1}" > hack/VERSION
  sed -i.bak -e "s/^version:.*/version: ${1#v}/" -e "s/^appVersion:.*/appVersion: ${1}/" "${CHART}" && rm -f "${CHART}.bak"
  echo "Version set to ${1} (chart ${1#v})"
}

function commit {
  if [ $# -ne 1 ]; then
    echo 1>&2 "Usage: $0 commit <tag>"
    exit 1
  fi

  git commit -s -m "release($1): prepare release" -m "This is the official $1 release."
}

# Creates release/<tag> from the latest main with the version bump and the
# changelog, and commits it. Review the commit, then run "$0 pr <tag>".
function prepare {
  if [ $# -ne 1 ]; then
    echo 1>&2 "Usage: $0 prepare <tag>"
    exit 1
  fi

  local tag="${1}"
  require_tag "${tag}"

  if [ -n "$(git status --porcelain)" ]; then
    echo 1>&2 "The working tree has uncommitted changes; commit or stash them first."
    exit 1
  fi

  git fetch --quiet --tags "${REMOTE}"

  if git rev-parse -q --verify "refs/tags/${tag}" >/dev/null; then
    echo 1>&2 "Tag ${tag} already exists."
    exit 1
  fi

  git checkout -b "release/${tag}" "${REMOTE}/${MAIN_BRANCH}"

  local previous
  previous=$(previous_tag "${tag}")
  if [ -z "${previous}" ]; then
    echo 1>&2 "No release before ${tag} found on ${REMOTE}."
    exit 1
  fi
  sed -i.bak "s/^previous = .*/previous = \"${previous}\"/" hack/release.toml && rm -f hack/release.toml.bak
  echo "Release notes cover ${previous}..${tag}"

  bump "${tag}"
  changelog "${tag}"

  git add hack/VERSION "${CHART}" CHANGELOG.md hack/release.toml
  commit "${tag}"

  echo
  echo "Prepared release/${tag}. Check the commit (git show), then run: $0 pr ${tag}"
}

# Pushes release/<tag> and opens the release PR with the release notes as body.
function pr {
  if [ $# -ne 1 ]; then
    echo 1>&2 "Usage: $0 pr <tag>"
    exit 1
  fi

  local tag="${1}" notes
  require_tag "${tag}"

  if [ "$(git rev-parse --abbrev-ref HEAD)" != "release/${tag}" ]; then
    echo 1>&2 "Not on release/${tag}; run '$0 prepare ${tag}' first."
    exit 1
  fi

  notes=$(mktemp)
  trap 'rm -f "${notes}"' RETURN
  release-notes "${notes}" "${tag}"

  git push -u "${REMOTE}" "release/${tag}"
  gh pr create --base "${MAIN_BRANCH}" --head "release/${tag}" \
    --title "release(${tag}): prepare release" --body-file "${notes}"
}

function cherry-pick {
  if [ $# -ne 2 ]; then
    echo 1>&2 "Usage: $0 cherry-pick <commit> <branch>"
    exit 1
  fi

  git checkout "$2"
  git fetch "${REMOTE}"
  git rebase "${REMOTE}/$2"
  git cherry-pick -x "$1"
}

if declare -f "$1" > /dev/null
then
  cmd="$1"
  shift
  $cmd "$@"
else
  cat <<USAGE
Usage:
  prepare <tag>:               Create release/<tag> from ${MAIN_BRANCH}, bump hack/VERSION and the Helm chart, update CHANGELOG.md and commit.
  pr <tag>:                    Push release/<tag> and open the release PR with the release notes.
  bump <tag>:                  Set the version in hack/VERSION and the Helm chart.
  commit <tag>:                Create the official release commit.
  changelog <tag>:             Prepend the release notes for <tag> to CHANGELOG.md.
  release-notes <file> <tag>:  Write the release notes for <tag> to <file>.
  cherry-pick <commit> <branch>: Cherry-pick a commit into a release branch.
USAGE

  exit 1
fi
