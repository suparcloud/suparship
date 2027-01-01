#!/usr/bin/env bash
# Read-only gate for the two-Cluster Shipnotes Kind fixture. Run before
# production approval and again with prod after promotion or rollback.
set -euo pipefail
env=${1:?usage: verify-shipnotes-release.sh staging|prod FREIGHT DEPLOYMENT_SHA API_DIGEST}
freight=${2:?missing Kargo Freight}
revision=${3:?missing Git deployment branch commit}
digest=${4:?missing API image digest}
[[ $digest =~ ^sha256:[0-9a-f]{64}$ && $revision =~ ^[a-f0-9]{40}$ ]] || exit 2
case "$env" in
  staging) targets='["demo-shipnotes-shipnotes-east","demo-shipnotes-staging-cluster"]' ;;
  prod) targets='["demo-shipnotes-prod-cluster"]' ;;
  *) exit 2 ;;
esac
tmp=$(mktemp -d)
trap 'rm -f "$tmp/dev" "$tmp/east"; rmdir "$tmp"' EXIT
kind get kubeconfig --name suparship-dev >"$tmp/dev"
control() { kubectl --kubeconfig "$tmp/dev" --context kind-suparship-dev -n kargo-shipnotes "$@"; }
verify_stage() {
  control get freight "$freight" -o json | jq -e --arg stage "release-$env" '
    .status.verifiedIn[$stage].verifiedAt != null and .status.currentlyIn[$stage] != null' >/dev/null
  control get stage "release-$env" -o json | jq -e --arg freight "$freight" --arg rev "$revision" --argjson apps "$targets" '
    .status.lastPromotion.freight.name == $freight and
    .status.lastPromotion.status.phase == "Succeeded" and
    (.metadata.generation as $g | any(.status.conditions[]; .type=="Ready" and .status=="True" and .observedGeneration==$g)) and
    ([.status.health.output[].applicationStatuses[]] |
      (map(.Name)|sort)==$apps and all(.[]; .Namespace=="argocd" and .health.status=="Healthy" and
        .sync.status=="Synced" and (.sync.revisions|length)==3 and all(.sync.revisions[]; .==$rev)))' >/dev/null
}
verify_api() {
  local config=$1 replicas=$2
  kubectl --kubeconfig "$config" -n "shipnotes-$env" get deploy shipnotes-api -o json |
    jq -e --arg digest "$digest" --argjson n "$replicas" '
      .metadata.generation==.status.observedGeneration and .spec.replicas==$n and
      .status.updatedReplicas==$n and .status.availableReplicas==$n and .status.replicas==$n and
      any(.spec.template.spec.containers[]; .image|endswith("@"+$digest))' >/dev/null
  kubectl --kubeconfig "$config" get --raw "/api/v1/namespaces/shipnotes-$env/services/shipnotes-api:8000/proxy/api/notes" |
    jq -e 'type=="array"' >/dev/null
  echo "$env $(basename "$config") API and database ready ($replicas replicas)"
}
verify_stage
verify_api "$tmp/dev" 2
if [[ $env == staging ]]; then
  kind get kubeconfig --name shipnotes-east >"$tmp/east"
  verify_api "$tmp/east" 3
fi
verify_stage
