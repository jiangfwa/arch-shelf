#!/bin/sh
# Restore drill: restore the live backup into an isolated namespace and verify it.
#
#   scripts/restore-drill.sh run        new drill from an empty volume
#   scripts/restore-drill.sh reverify   re-run verify on an existing drill
#   scripts/restore-drill.sh cleanup    remove a drill that passed
#
# "run" needs the namespace to be absent, so every run proves a restore from
# an empty volume. It never deletes anything. "cleanup" refuses unless the
# last run or reverify of this drill passed.
#
# One operator at a time: the result annotation is not a lock, so do not run
# cleanup and reverify on the same drill from two terminals at once.
set -eu

CTX="${KUBE_CONTEXT:?set KUBE_CONTEXT to the target cluster context}"
NS="${SHELF_DRILL_NAMESPACE:-arch-shelf-drill}"
OVERLAY="${SHELF_DRILL_OVERLAY:?set SHELF_DRILL_OVERLAY to the restore-drill overlay directory}"
MARK=arch-shelf/drill-result

die() { echo "drill: $*" >&2; exit 1; }
k() { kubectl --context="$CTX" -n "$NS" "$@"; }

# owned: the namespace exists and was created by this script.
owned() {
  owner=$(kubectl --context="$CTX" get namespace "$NS" -o jsonpath='{.metadata.annotations.app\.kubernetes\.io/managed-by}') \
    || die "no drill namespace"
  [ "$owner" = restore-drill.sh ] || die "namespace $NS was not created by this script"
}

# do_verify clears any old result first, so a failed or interrupted verify can
# never leave an earlier "passed" behind. The report goes to the terminal and
# to drill-report.json in the current directory.
do_verify() {
  k annotate namespace "$NS" "$MARK=running" --overwrite >/dev/null || die "could not mark the drill as running"
  # Write to a private temp file; keep the previous report unless this run
  # produced a real JSON report.
  tmp=$(umask 077 && mktemp "${TMPDIR:-/tmp}/drill-report.XXXXXX") || die "mktemp failed"
  rc=0
  k exec arch-shelf-writer-0 -c arch-shelf -- /arch-shelf verify >"$tmp" || rc=$?
  if grep -q '"ok":' "$tmp"; then
    mv "$tmp" drill-report.json
    cat drill-report.json
    saved="report in drill-report.json"
  else
    rm -f -- "$tmp"
    saved="this run produced no report; drill-report.json (if any) is from an earlier run"
  fi
  if [ "$rc" -eq 0 ]; then
    k annotate namespace "$NS" "$MARK=passed" --overwrite >/dev/null || die "verify passed but the result could not be recorded"
    echo "drill: PASSED ($saved). Remove it with: $0 cleanup"
  else
    k annotate namespace "$NS" "$MARK=failed" --overwrite >/dev/null || echo "drill: could not record the failed result; it stays 'running'" >&2
    die "FAILED (verify exit $rc); namespace $NS kept for inspection ($saved)"
  fi
}

case "${1:-}" in
run)
  rendered=$(kubectl kustomize "$OVERLAY") || die "overlay does not render"
  if printf '%s\n' "$rendered" | grep -Eq '<(account-id|cluster-id|bucket|tag|company-domain|acme-email)>'; then
    die "fill the placeholders in the overlays first"
  fi
  # A new namespace each run: an old drill must be cleaned up (or inspected
  # with reverify) first.
  kubectl --context="$CTX" create namespace "$NS" || die "namespace $NS already exists; use reverify or cleanup"
  k annotate namespace "$NS" "$MARK=running" app.kubernetes.io/managed-by=restore-drill.sh --overwrite >/dev/null
  head -c 48 /dev/urandom | k create secret generic arch-shelf-csrf --from-file=key=/dev/stdin
  printf '%s\n' "$rendered" | kubectl --context="$CTX" apply -f -
  k rollout status statefulset/arch-shelf-writer --timeout=30m || die "writer did not become Ready; namespace kept"
  k logs arch-shelf-writer-0 -c restore | tail -5
  do_verify
  ;;
reverify)
  owned
  do_verify
  ;;
cleanup)
  owned
  result=$(kubectl --context="$CTX" get namespace "$NS" -o jsonpath="{.metadata.annotations.arch-shelf/drill-result}")
  [ "$result" = passed ] || die "last drill result is '$result'; not deleting. Inspect it, or reverify first"
  pv=$(k get pvc arch-shelf-drill-data -o jsonpath='{.spec.volumeName}' 2>/dev/null || true)
  kubectl --context="$CTX" delete namespace "$NS"
  if [ -n "$pv" ]; then
    echo "drill: PV $pv uses Retain. Delete it and its NAS subpath by hand:"
    echo "  kubectl --context=$CTX get pv $pv -o jsonpath='{.spec.csi.volumeAttributes.path}'"
  fi
  ;;
*)
  echo "usage: $0 run|reverify|cleanup" >&2
  exit 2
  ;;
esac
