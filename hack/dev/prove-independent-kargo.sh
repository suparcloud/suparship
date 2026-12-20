#!/usr/bin/env bash
# Disposable Kargo/Argo delivery proof. Uses only the named local kind context.
set -euo pipefail
context=kind-suparship-dev
id="delivery-proof-$(date +%s)-${RANDOM}"
kargo="kargo-${id}"
work="${id}"
argo=argocd
root=$(mktemp -d)
port_pid=''
created_ns=false
created_project=false
created_argo=false
k() { kubectl --context "$context" "$@"; }
cleanup() {
  set +e
  if [[ "$created_argo" == true ]]; then
    k -n "$argo" delete applications.argoproj.io -l "proof.suparship.io/id=$id" --wait=false >/dev/null 2>&1
    k -n "$argo" delete appprojects.argoproj.io "$id" --wait=false >/dev/null 2>&1
  fi
  if [[ "$created_project" == true ]]; then k delete projects.kargo.akuity.io "$kargo" --wait=false >/dev/null 2>&1; fi
  if [[ "$created_ns" == true ]]; then k delete namespace "$work" --wait=false >/dev/null 2>&1; fi
  if [[ -n "$port_pid" ]]; then kill "$port_pid" 2>/dev/null; wait "$port_pid" 2>/dev/null; fi
  rm -rf "$root"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
for cmd in kubectl git jq go; do command -v "$cmd" >/dev/null; done
k get namespace kargo "$argo" >/dev/null
# Never adopt an existing fixture, even on a name collision.
if k get ns "$work" >/dev/null 2>&1 || k get project.kargo.akuity.io "$kargo" >/dev/null 2>&1 || k -n "$argo" get appproject "$id" >/dev/null 2>&1; then
  echo "Proof resource collision: $id" >&2; exit 1
fi
printf 'fixture=%s context=%s\n' "$id" "$context"
k create namespace "$work" >/dev/null
created_ns=true
cat <<YAML | k -n "$work" create -f - >/dev/null
apiVersion: v1
kind: Pod
metadata:
  name: git
spec:
  restartPolicy: Never
  containers:
  - name: git
    image: quay.io/argoproj/argocd:v2.13.0
    imagePullPolicy: IfNotPresent
    command: [sh, -ec]
    args:
    - |
      git init --bare /tmp/proof.git
      git -C /tmp/proof.git config http.receivepack true
      git -C /tmp/proof.git symbolic-ref HEAD refs/heads/main
      while [ ! -x /tmp/git-http ]; do sleep 1; done
      exec /tmp/git-http
    ports: [{containerPort: 9418}]
---
apiVersion: v1
kind: Service
metadata:
  name: git
spec:
  selector: {proof.suparship.io/git: "$id"}
  ports: [{port: 9418, targetPort: 9418}]
YAML
k -n "$work" label pod git "proof.suparship.io/git=$id" >/dev/null
k -n "$work" wait --for=condition=Ready pod/git --timeout=90s >/dev/null
# Kargo's Warehouse accepts HTTP(S) and SSH, not git://. Build a small
# standard-library CGI adapter locally and copy it into the disposable pod.
cat > "$root/git-http.go" <<'GO'
package main
import ("log"; "net/http"; "net/http/cgi")
func main() {
    handler := &cgi.Handler{Path:"/usr/lib/git-core/git-http-backend", Dir:"/tmp", Env:[]string{"GIT_PROJECT_ROOT=/tmp", "GIT_HTTP_EXPORT_ALL=1"}}
    log.Fatal(http.ListenAndServe(":9418", handler))
}
GO
arch=$(k get node -o jsonpath='{.items[0].status.nodeInfo.architecture}')
GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -o "$root/git-http" "$root/git-http.go"
k -n "$work" cp "$root/git-http" git:/tmp/git-http.tmp
k -n "$work" exec git -- sh -ec 'chmod +x /tmp/git-http.tmp; mv /tmp/git-http.tmp /tmp/git-http'
k -n "$work" port-forward --address 127.0.0.1 svc/git :9418 >"$root/port.log" 2>&1 &
port_pid=$!
for _ in $(seq 1 40); do
  port=$(sed -nE 's/.*127\.0\.0\.1:([0-9]+) -> 9418/\1/p' "$root/port.log" | head -1)
  [[ -n "$port" ]] && break
  sleep 1
done
[[ -n "$port" ]] || { cat "$root/port.log" >&2; exit 1; }
local_repo="http://127.0.0.1:${port}/proof.git"
repo="http://git.${work}.svc.cluster.local:9418/proof.git"
git init -q -b main "$root/source"
cd "$root/source"
git config user.name 'Delivery Proof'
git config user.email 'proof@example.invalid'
git remote add origin "$local_repo"
for _ in $(seq 1 20); do if git ls-remote origin >/dev/null 2>&1; then break; fi; sleep 1; done
mkdir -p charts/probe/templates envs/test/project/{a,b}
cat > charts/probe/Chart.yaml <<'YAML'
apiVersion: v2
name: proof
version: 0.1.0
YAML
cat > charts/probe/templates/configmap.yaml <<'YAML'
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .Release.Name }}
data:
  version: {{ .Values.version | quote }}
YAML
write_value() { printf 'version: "%s"\n' "$2" >"envs/test/project/$1/values.yaml"; }
write_value a a1; write_value b b1
git add .; git commit -qm 'seed two services'
seed=$(git rev-parse HEAD)
git push --atomic -q origin "$seed:refs/heads/main" "$seed:refs/heads/service-a" "$seed:refs/heads/service-b"
cat <<YAML | k create -f - >/dev/null
apiVersion: kargo.akuity.io/v1alpha1
kind: Project
metadata:
  name: $kargo
YAML
created_project=true
for _ in $(seq 1 30); do k get ns "$kargo" >/dev/null 2>&1 && break; sleep 1; done
k get ns "$kargo" >/dev/null
cat <<YAML | k -n "$argo" create -f - >/dev/null
apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
  name: $id
spec:
  sourceRepos: ["$repo"]
  destinations:
  - server: https://kubernetes.default.svc
    namespace: $work
  namespaceResourceWhitelist:
  - group: ""
    kind: ConfigMap
YAML
created_argo=true
app() {
  local variant=$1 service=$2 ref=$3 stage=$4
  local name="$id-$variant-$service"
  cat <<YAML | k -n "$argo" create -f - >/dev/null
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: $name
  labels: {proof.suparship.io/id: "$id"}
  annotations: {kargo.akuity.io/authorized-stage: "$kargo:$stage"}
spec:
  project: $id
  destination:
    server: https://kubernetes.default.svc
    namespace: $work
  sources:
  - repoURL: $repo
    targetRevision: $ref
    ref: appvalues
  - repoURL: $repo
    targetRevision: $ref
    path: charts/probe
    helm:
      releaseName: $variant-$service
      valueFiles: ["\$appvalues/envs/test/project/$service/values.yaml"]
  syncPolicy:
    automated: {prune: true, selfHeal: true}
YAML
}
app per a service-a per-a
app per b service-b per-b
app aggregate a service-a aggregate
app aggregate b service-b aggregate
app shared b main shared-b
cat <<YAML | k -n "$kargo" create -f - >/dev/null
apiVersion: kargo.akuity.io/v1alpha1
kind: Warehouse
metadata:
  name: releases
spec:
  interval: 15s
  freightCreationPolicy: Automatic
  subscriptions:
  - git:
      repoURL: $repo
      branch: main
      discoveryLimit: 10
YAML
steps() {
  local revision=$1; shift
  printf '%s\n' "$@" | jq -Rsc --arg id "$id" --arg repo "$repo" --arg rev "$revision" 'split("\n")|map(select(length>0)|{name:($id+"-"+.),namespace:"argocd",sources:[{repoURL:$repo,desiredRevision:$rev}]})|[{uses:"argocd-update",config:{apps:.}}]'
}
stage() {
  local name=$1; shift
  jq -n --arg n "$name" --argjson steps "$(steps "$seed" "$@")" '{apiVersion:"kargo.akuity.io/v1alpha1",kind:"Stage",metadata:{name:$n},spec:{requestedFreight:[{origin:{kind:"Warehouse",name:"releases"},sources:{direct:true}}],promotionTemplate:{spec:{steps:$steps}}}}' | k -n "$kargo" create -f - >/dev/null
}
stage per-a per-a
stage per-b per-b
stage aggregate aggregate-a aggregate-b
stage shared-b shared-b
freight_for() {
  local revision=$1 name=''
  k -n "$kargo" annotate warehouse releases kargo.akuity.io/refresh="$(date +%s)" --overwrite >/dev/null
  for _ in $(seq 1 45); do
    name=$(k -n "$kargo" get freight -o json | jq -r --arg r "$revision" '.items[] | select(any(.commits[]?; .id==$r)) | .metadata.name' | head -1)
    if [[ -n "$name" ]]; then printf '%s' "$name"; return 0; fi
    sleep 2
  done
  k -n "$kargo" get warehouse releases -o json | jq '.status' >&2
  echo "Freight discovery timeout for $revision" >&2; return 1
}
promote() {
  local stage=$1 ordinal=$2 freight=$3 revision=$4; shift 4
  local name="$stage.$ordinal.${freight:0:7}"
  jq -n --arg n "$name" --arg stage "$stage" --arg freight "$freight" --argjson steps "$(steps "$revision" "$@")" '{apiVersion:"kargo.akuity.io/v1alpha1",kind:"Promotion",metadata:{name:$n},spec:{stage:$stage,freight:$freight,steps:$steps}}' | k -n "$kargo" create -f - >/dev/null
}
refresh_apps() {
  k -n "$argo" annotate applications -l "proof.suparship.io/id=$id" argocd.argoproj.io/refresh=hard --overwrite >/dev/null
}
wait_app() {
  local name="$id-$1" revision=$2 expected=$3
  local actual=''
  for _ in $(seq 1 45); do
    actual=$(k -n "$argo" get application "$name" -o json | jq -r '[.status.sync.status,.status.health.status,((.status.sync.revisions // [])|join(","))]|join(" ")')
    if [[ "$actual" == "Synced Healthy $revision,$revision" ]] && [[ "$(k -n "$work" get configmap "$1" -o jsonpath='{.data.version}' 2>/dev/null || true)" == "$expected" ]]; then
      printf 'app=%s revision=%s value=%s health=Healthy\n' "$1" "$revision" "$expected"; return 0
    fi
    sleep 2
  done
  printf 'App timeout: %s %s expected %s\n' "$name" "$actual" "$revision" >&2
  k -n "$argo" get application "$name" -o json | jq '.status.conditions' >&2
  return 1
}
wait_stage() {
  local stage=$1 ordinal=$2 freight=$3 name="$1.$2.${3:0:7}" phase=''
  for attempt in $(seq 1 45); do
    if (( attempt % 5 == 0 )); then k -n "$kargo" annotate stage "$stage" kargo.akuity.io/refresh="$(date +%s)" --overwrite >/dev/null; fi
    phase=$(k -n "$kargo" get promotion "$name" -o jsonpath='{.status.phase}')
    if [[ "$phase" == Failed || "$phase" == Errored || "$phase" == Aborted ]]; then
      k -n "$kargo" get promotion "$name" -o json | jq '.status' >&2; return 1
    fi
    if [[ "$phase" == Succeeded ]] && k -n "$kargo" get freight "$freight" -o json | jq -e --arg stage "$stage" '(.status.verifiedIn // {})|has($stage)' >/dev/null; then
      k -n "$kargo" get stage "$stage" -o json | jq -c --arg stage "$stage" '{stage:$stage,promotionPhase:.status.lastPromotion.status.phase,health:.status.health.status,lastPromotion:.status.lastPromotion.name}'
      return 0
    fi
    sleep 2
  done
  printf 'Stage timeout: %s %s\n' "$stage" "$phase" >&2
  k -n "$kargo" get promotion "$name" -o json | jq '.status' >&2
  return 1
}
refs() { git ls-remote --heads origin | sort -k2; }
assert_ref() { [[ "$(git ls-remote origin "refs/heads/$1" | cut -f1)" == "$2" ]]; }
# Bootstrap stage health from the same immutable baseline.
f0=$(freight_for "$seed")
refresh_apps
for v in per-a aggregate-a; do wait_app "$v" "$seed" a1; done
for v in per-b aggregate-b shared-b; do wait_app "$v" "$seed" b1; done
promote per-a 01 "$f0" "$seed" per-a
promote per-b 01 "$f0" "$seed" per-b
promote aggregate 01 "$f0" "$seed" aggregate-a aggregate-b
promote shared-b 01 "$f0" "$seed" shared-b
for s in per-a per-b aggregate shared-b; do wait_stage "$s" 01 "$f0"; done
# A project deployment creates just one commit. The test coordinator publishes
# the Git transaction, then Kargo reconciles and verifies either two independent
# stages or one project stage. Neither Kargo path makes another Git commit.
write_value a a2; write_value b b2
git add envs; git commit -qm 'project promotion A2/B2'
project=$(git rev-parse HEAD)
[[ "$(git rev-list --count "$seed..$project")" == 1 ]]
git merge-base --is-ancestor "$seed" "$project"
git push --atomic -q --force-with-lease="refs/heads/main:$seed" --force-with-lease="refs/heads/service-a:$seed" --force-with-lease="refs/heads/service-b:$seed" origin "$project:refs/heads/main" "$project:refs/heads/service-a" "$project:refs/heads/service-b"
printf 'projectCommit=%s changedPaths:\n' "$project"; git diff --name-only "$seed" "$project"
refs
f1=$(freight_for "$project")
refresh_apps
promote per-a 02 "$f1" "$project" per-a
promote per-b 02 "$f1" "$project" per-b
promote aggregate 02 "$f1" "$project" aggregate-a aggregate-b
promote shared-b 02 "$f1" "$project" shared-b
for v in per-a aggregate-a; do wait_app "$v" "$project" a2; done
for v in per-b aggregate-b shared-b; do wait_app "$v" "$project" b2; done
for s in per-a per-b aggregate shared-b; do wait_stage "$s" 02 "$f1"; done
# One independent change advances only Service A's ref. The shared-ref control
# demonstrates that Service B's content is unchanged but its reported revision moves.
write_value a a3
git add envs; git commit -qm 'independent A3'
independent=$(git rev-parse HEAD)
[[ "$(git diff --name-only "$project" "$independent")" == envs/test/project/a/values.yaml ]]
git merge-base --is-ancestor "$project" "$independent"
# A stale expected canonical tip must reject the entire push, even the new ref.
if git push --atomic --force-with-lease="refs/heads/main:$seed" origin "$independent:refs/heads/main" "$independent:refs/heads/rejected" >"$root/stale.log" 2>&1; then
  echo "Stale atomic push unexpectedly succeeded" >&2; exit 1
fi
assert_ref main "$project"; assert_ref service-a "$project"; assert_ref service-b "$project"
[[ -z "$(git ls-remote origin refs/heads/rejected)" ]]
printf 'staleAtomicPush=rejected allRefsUnchanged=true\n'
git push --atomic -q --force-with-lease="refs/heads/main:$project" --force-with-lease="refs/heads/service-a:$project" origin "$independent:refs/heads/main" "$independent:refs/heads/service-a"
assert_ref main "$independent"; assert_ref service-a "$independent"; assert_ref service-b "$project"
printf 'independentCommit=%s changedPaths:\n' "$independent"; git diff --name-only "$project" "$independent"
refs
f2=$(freight_for "$independent")
refresh_apps
promote per-a 03 "$f2" "$independent" per-a
promote aggregate 03 "$f2" "$independent" aggregate-a
for v in per-a aggregate-a; do wait_app "$v" "$independent" a3; done
for v in per-b aggregate-b; do wait_app "$v" "$project" b2; done
wait_app shared-b "$independent" b2
wait_stage per-a 03 "$f2"
wait_stage aggregate 03 "$f2"
# Service B's original Promotion and verification still exist. Its immutable
# ref and observed source revisions were asserted above.
k -n "$kargo" get stage per-b -o json | jq -e --arg name "per-b.02.${f1:0:7}" '.status.lastPromotion.name==$name and .status.health.status=="Healthy"' >/dev/null
k -n "$kargo" get freight "$f1" -o json | jq -e '.status.verifiedIn|has("per-b")' >/dev/null
# Explicitly refresh the disposable shared-ref Stage and observe the old SHA
# health check against its newer shared-main revision.
for attempt in $(seq 1 20); do
  k -n "$kargo" annotate stage shared-b kargo.akuity.io/refresh="$(date +%s)" --overwrite >/dev/null
  health=$(k -n "$kargo" get stage shared-b -o jsonpath='{.status.health.status}')
  [[ "$health" != Healthy && -n "$health" ]] && break
  sleep 2
done
[[ "$health" != Healthy && -n "$health" ]]
k -n "$kargo" get stage aggregate -o json | jq -e --arg app "$id-aggregate-a" --arg revision "$independent" '.status.lastPromotion.status.healthChecks[0].config.apps == [{name:$app,namespace:"argocd",desiredRevisions:[$revision,$revision]}]' >/dev/null
for s in per-b aggregate shared-b; do k -n "$kargo" get stage "$s" -o json | jq -c '{stage:.metadata.name,promotionPhase:.status.lastPromotion.status.phase,health:.status.health.status,lastPromotion:.status.lastPromotion.name,issues:.status.health.issues}'; done
printf 'PASS: one atomic Project commit, independent ref remained stable, shared-ref control advanced; actual Kargo and Argo verified both topologies.\n'
