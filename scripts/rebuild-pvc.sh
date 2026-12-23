#!/bin/sh
# Rebuild arch-shelf onto a new PVC with traffic off until verify passes.
#
#   scripts/rebuild-pvc.sh <new-pvc-name>
#
# Before running:
#   - create the new PVC in namespace arch-shelf and wait until it is Bound;
#   - set the same name in $SHELF_OVERLAY/data-pvc.yaml, so the
#     overlay and the cluster agree (the script refuses to start otherwise).
#
# Traffic stays off until every check passes. On failure the script stops and
# prints the real Ingress state. Fix the problem and run it again.
set -eu

CTX="${KUBE_CONTEXT:?set KUBE_CONTEXT to the target cluster context}"
NS="${SHELF_NAMESPACE:-arch-shelf}"
OVERLAY="${SHELF_OVERLAY:?set SHELF_OVERLAY to the production overlay directory}"
LABEL=arch-shelf/ingress
STAGE=precheck

k() { kubectl --context="$CTX" -n "$NS" "$@"; }

die() {
  DIED=1
  echo "rebuild: $*" >&2
  case "$STAGE" in
  precheck) echo "rebuild: nothing was changed; traffic is as before" >&2 ;;
  *)
    if n=$(k get ingress -l "$LABEL" -o name 2>/dev/null); then
      if [ -z "$n" ]; then
        echo "rebuild: traffic is OFF (no arch-shelf Ingress)" >&2
      else
        echo "rebuild: Ingresses present, check them:" >&2
        echo "$n" >&2
      fi
    else
      echo "rebuild: could not read Ingress state; check it by hand" >&2
    fi
    ;;
  esac
  exit 1
}

# check_pods <want-pvc>: every arch-shelf pod must be Ready, not terminating,
# and mount <want-pvc> as volume "data"; there must be exactly 2 view pods and
# 1 writer pod. A failed query is a failure.
check_pods() {
  want="$1"
  out=$(k get pods -l app.kubernetes.io/name=arch-shelf -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.metadata.labels.app\.kubernetes\.io/component}{" "}{.metadata.deletionTimestamp}{"|"}{range .spec.volumes[?(@.name=="data")]}{.persistentVolumeClaim.claimName}{end}{"|"}{range .status.conditions[?(@.type=="Ready")]}{.status}{end}{"\n"}{end}') \
    || die "could not list pods"
  views=0
  writers=0
  bad=""
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    name=${line%% *}
    rest=${line#* }
    comp=${rest%% *}
    rest=${rest#* }
    deleting=${rest%%|*}
    rest=${rest#*|}
    claim=${rest%%|*}
    ready=${rest#*|}
    if [ -n "$deleting" ] || [ "$ready" != True ] || [ "$claim" != "$want" ]; then
      bad="$bad $name(claim=$claim ready=$ready deleting=${deleting:-no})"
      continue
    fi
    case "$comp" in
    view) views=$((views + 1)) ;;
    writer) writers=$((writers + 1)) ;;
    *) bad="$bad $name(component=$comp)" ;;
    esac
  done <<EOF
$out
EOF
  [ -z "$bad" ] || die "pods not ready on $want:$bad"
  [ "$views" -eq 2 ] || die "want 2 Ready view pods on $want, have $views"
  [ "$writers" -eq 1 ] || die "want 1 Ready writer pod on $want, have $writers"
}

# Any command that fails under set -e still reports where things stand.
on_exit() {
  rc=$?
  if [ "$rc" -ne 0 ] && [ "$STAGE" != precheck ] && [ -z "${DIED:-}" ]; then
    DIED=1
    die "a command failed (exit $rc) at stage $STAGE"
  fi
}
trap on_exit EXIT

[ $# -eq 1 ] || { echo "usage: $0 <new-pvc-name>" >&2; exit 2; }
NEW="$1"

# --- precheck: nothing is changed yet -------------------------------------
phase=$(k get pvc "$NEW" -o jsonpath='{.status.phase}') || die "PVC $NEW not found"
[ "$phase" = Bound ] || die "PVC $NEW is $phase, want Bound"

rendered=$(kubectl kustomize "$OVERLAY") || die "overlay does not render"
if printf '%s\n' "$rendered" | grep -Eq '<(account-id|cluster-id|bucket|tag|company-domain|acme-email)>'; then
  die "placeholders left in the overlay; fill them before a rebuild"
fi
claims=$(printf '%s\n' "$rendered" | awk '/claimName:/{print $2}' | sort -u)
[ "$claims" = "$NEW" ] || die "overlay mounts '$claims', want '$NEW'; edit $SHELF_OVERLAY/data-pvc.yaml first"

# "parked": the same objects, but with the scheduled reconcile off and both
# workloads at 0 replicas. Applying it can never start a pod or the 03:00 run.
parked=$(printf '%s\n' "$rendered" | awk '
  /^kind: (Deployment|StatefulSet)$/ { wl = 1 }
  /^---$/ { wl = 0; app = 0 }
  wl && /^  name: arch-shelf-(view|writer)$/ { app = 1 }
  wl && app && /^  replicas: [0-9]+$/ { print "  replicas: 0"; next }
  /^  SHELF_RECONCILE_SCHEDULE: / { print "  SHELF_RECONCILE_SCHEDULE: never"; next }
  { print }')
[ "$(printf '%s\n' "$parked" | grep -c '^  replicas: 0$')" -eq 2 ] || die "could not set 0 replicas on view and writer in the render"
printf '%s\n' "$parked" | grep -q '^  SHELF_RECONCILE_SCHEDULE: never$' || die "could not set schedule never in the render"

# The Ingress set we expect at the end, worked out before traffic goes off.
want_ing=$(printf '%s\n' "$rendered" | kubectl --context="$CTX" apply --dry-run=client -f - --selector="$LABEL" -o name) \
  || die "could not list the overlay's Ingresses"
want_ing=$(printf '%s\n' "$want_ing" | sort)
[ -n "$want_ing" ] || die "the overlay has no Ingresses"

# --- stop traffic ----------------------------------------------------------
STAGE=stopped
echo "1/8 stop traffic: delete Ingresses"
k delete ingress -l "$LABEL" --ignore-not-found
left=$(k get ingress -l "$LABEL" -o name) || die "could not read Ingresses"
[ -z "$left" ] || die "Ingresses still present: $left"

echo "2/8 stop the old mounts and the daily reconcile"
k scale deployment/arch-shelf-view --replicas=0
k scale statefulset/arch-shelf-writer --replicas=0
k wait --for=delete pod -l app.kubernetes.io/name=arch-shelf --timeout=5m || die "old pods did not stop"
k patch configmap arch-shelf-writer-config --type merge -p '{"data":{"SHELF_RECONCILE_SCHEDULE":"never"}}'

echo "3/8 apply the parked overlay: both workloads name $NEW, 0 replicas, schedule never"
printf '%s\n' "$parked" | kubectl --context="$CTX" apply -f - --selector="!$LABEL"
n=$(k get pods -l app.kubernetes.io/name=arch-shelf -o name) || die "could not list pods"
[ -z "$n" ] || die "pods running after the parked apply: $n"

echo "4/8 start the writer; restore fills $NEW from OSS"
k scale statefulset/arch-shelf-writer --replicas=1
k rollout status statefulset/arch-shelf-writer --timeout=30m || die "writer did not become Ready"

echo "5/8 start the view pods"
k scale deployment/arch-shelf-view --replicas=2
k rollout status deployment/arch-shelf-view --timeout=10m || die "view did not become Ready"

echo "6/8 check pods and verify"
check_pods "$NEW"
k exec arch-shelf-writer-0 -c arch-shelf -- /arch-shelf verify || die "verify failed; see the report above"

echo "7/8 turn the daily reconcile back on"
printf '%s\n' "$rendered" | kubectl --context="$CTX" apply -f - --selector="!$LABEL"
k rollout restart statefulset/arch-shelf-writer
k rollout status statefulset/arch-shelf-writer --timeout=30m || die "writer restart failed"
k rollout status deployment/arch-shelf-view --timeout=10m || die "view not Ready after apply"
check_pods "$NEW"

echo "8/8 restore traffic"
STAGE=restoring
printf '%s\n' "$rendered" | kubectl --context="$CTX" apply -f - --selector="$LABEL" || die "Ingress apply failed"
have=$(k get ingress -l "$LABEL" -o name) || die "could not read Ingresses"
have=$(printf '%s\n' "$have" | sort)
[ "$want_ing" = "$have" ] || die "Ingresses do not match the overlay"

echo "rebuild: done; traffic is on, both workloads use $NEW"
