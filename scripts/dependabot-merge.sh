#!/usr/bin/env bash
# Merges a Dependabot pull request once every required check has passed on its
# exact commit. Called by .github/workflows/dependabot-merge.yml with REPO, SHA
# and BRANCH set. It never runs code from the pull request.
set -euo pipefail

# The vulnerability scan is not required: with two open problems, the fix for one
# would wait for the fix for the other for ever.
required=(go fuzz java web "codeql (go)" "codeql (javascript-typescript)" "codeql (java-kotlin)" "codeql (actions)")

pr=$(gh api "repos/$REPO/pulls?state=open&base=main&head=${REPO%%/*}:$BRANCH" --jq '.[0] // empty')
[ -n "$pr" ] || { echo "no open pull request for $BRANCH"; exit 0; }
number=$(jq -r .number <<<"$pr")
[ "$(jq -r .user.login <<<"$pr")" = "dependabot[bot]" ] || { echo "#$number is not from Dependabot"; exit 0; }
[ "$(jq -r .head.sha <<<"$pr")" = "$SHA" ] || { echo "#$number has moved on from $SHA"; exit 0; }

# Someone else's commit on the branch means a person has to look.
others=$(gh api --paginate "repos/$REPO/pulls/$number/commits" --jq '.[] | select(.author.login != "dependabot[bot]" or (.commit.verification.verified | not)) | .sha')
[ -z "$others" ] || { echo "#$number has commits that are not Dependabot's"; exit 0; }

# Only dependency lists may change. Workflow updates are left for a person,
# because a workflow can publish releases.
files=$(gh api --paginate "repos/$REPO/pulls/$number/files" --jq '.[].filename')
while read -r file; do
  case "$file" in
    go.mod|go.sum|web/package.json|web/package-lock.json|java/pom.xml) ;;
    *) echo "#$number changes $file: left for a person"; exit 0 ;;
  esac
done <<<"$files"

checks=$(gh api --paginate "repos/$REPO/commits/$SHA/check-runs?filter=latest" --jq '.check_runs[] | "\(.name)\t\(.status)\t\(.conclusion)\t\(.app.slug)"')
for name in "${required[@]}"; do
  grep -qxF "$name	completed	success	github-actions" <<<"$checks" || { echo "#$number: $name has not passed"; exit 0; }
done
if grep -v '^vulnerabilities	' <<<"$checks" | grep -P '\tcompleted\t(failure|cancelled|timed_out|action_required)\t'; then
  echo "#$number has a failed check"; exit 0
fi

gh api -X PUT "repos/$REPO/pulls/$number/merge" -f merge_method=squash -f sha="$SHA" --jq .message
