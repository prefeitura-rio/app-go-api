#!/usr/bin/env bash
set -euo pipefail

digest_a="sha256:$(printf 'a%.0s' {1..64})"
digest_b="sha256:$(printf 'b%.0s' {1..64})"
image="registry.example/go:staging@$digest_a"
hash_key=rollouts-pod-template-hash
reload_key=reloader.stakater.com/last-reloaded-from

# Synthetic Kubernetes responses and an HTTP smoke fixture. The patch double evaluates
# JSON Patch test operations against the version live at the time of the write.
case "${0##*/}" in
    kubectl)
        : "${SCENARIO:?}" "${STATE:?}"
        [[ $1 == --context=gke_rj-superapp-staging_us-central1_application && $2 == -n && $3 == go ]]
        shift 3
        case "$1 $2 $3" in
            'get rollouts.argoproj.io go')
                if [[ $SCENARIO == api-unavailable && -s $STATE/events ]]; then
                    exit 1
                fi
                jq -c --arg scenario "$SCENARIO" '
                    if $scenario == "unobserved" then .metadata.generation = 8
                    elif $scenario == "not-paused" then .status.pauseConditions[0].reason = "InconclusiveAnalysis"
                    elif ($scenario | startswith("deploy-unready")) and
                         ($scenario != "deploy-unready-replaced-paused" or .status.currentPodHash == "preview")
                      then .status.phase = "Progressing" | del(.status.pauseConditions, .status.controllerPause)
                    else . end
                ' "$STATE/rollout.json"
                ;;
            'get replicasets.apps go-stable'|'get replicasets.apps go-preview'|'get replicasets.apps go-replacement')
                hash=${3#go-}
                current_image=$image
                if [[ $hash == stable && $SCENARIO == deploy* ]]; then
                    current_image="registry.example/go:staging@$digest_b"
                fi
                jq -nc --arg hash "$hash" --arg key "$hash_key" --arg reload "$reload_key" \
                    --arg image "$current_image" --arg init "registry.example/init@$digest_a" \
                    --arg other_init "registry.example/init@$digest_b" --arg scenario "$SCENARIO" '
                    def owner($uid): {controller:true, apiVersion:"argoproj.io/v1alpha1", kind:"Rollout", name:"go", uid:$uid};
                    {metadata: {uid: ("rs-" + $hash), name: ("go-" + $hash), labels:{($key):$hash}, ownerReferences:[owner("rollout-uid")]},
                     spec: {selector:{matchLabels:{app:"go", ($key):$hash}}, template: {
                         metadata:{labels:{app:"go", ($key):$hash}},
                         spec:{containers:[{name:"go", image:$image}], initContainers:[{name:"init", image:$init}],
                               volumes:[{name:"runtime", emptyDir:{}}]}
                     }}}
                    | if $hash == "preview" then
                        .spec.template.metadata.annotations[$reload] = "{\"kind\":\"ConfigMap\",\"name\":\"synthetic-config\",\"hash\":\"changed\"}"
                        | if $scenario == "missing-digest" then .spec.template.spec.containers[0].image = "registry.example/go:staging"
                          elif $scenario == "different-init" then .spec.template.spec.initContainers[0].image = $other_init
                          elif $scenario == "other-change" then .spec.template.spec.volumes[0].emptyDir.medium = "Memory"
                          elif $scenario == "foreign-owner" then .metadata.ownerReferences = [owner("other-uid")]
                          elif $scenario == "annotation-mismatch" then .spec.template.metadata.annotations[$reload] = "unrelated"
                          else . end
                      elif $scenario == "no-annotation-change" then
                        .spec.template.metadata.annotations[$reload] = "{\"kind\":\"ConfigMap\",\"name\":\"synthetic-config\",\"hash\":\"changed\"}"
                      elif $scenario == "configmap-reloaded-again" then
                        .spec.template.metadata.annotations[$reload] = "{\"kind\":\"ConfigMap\",\"name\":\"synthetic-config\",\"hash\":\"previous\"}"
                      else . end'
                ;;
            'get pods -l'|'get pod go-preview-pod'|'get pod go-replacement-pod')
                hash=preview
                if [[ ${4:-} == "app=go,$hash_key=replacement" || $3 == go-replacement-pod ]]; then hash=replacement; fi
                pod=$(jq -nc --arg key "$hash_key" --arg hash "$hash" '{metadata:{uid:("pod-"+$hash),name:("go-"+$hash+"-pod"),labels:{($key):$hash},
                         ownerReferences:[{controller:true,apiVersion:"apps/v1",kind:"ReplicaSet",name:("go-"+$hash),uid:("rs-"+$hash)}]},
                         status:{phase:"Running",conditions:[{type:"Ready",status:"True"}]}}')
                if [[ $2 == pods ]]; then
                    [[ $4 == "app=go,$hash_key=$hash" ]]
                    jq -nc --argjson pod "$pod" '{items:[$pod]}'
                else
                    if [[ $SCENARIO == replaced-pod ]]; then
                        jq -c '.metadata.uid = "another-pod"' <<<"$pod"
                    else
                        printf '%s\n' "$pod"
                    fi
                fi
                ;;
            'port-forward --address=127.0.0.1 --pod-running-timeout=15s')
                [[ ( $4 == pod/go-preview-pod || $4 == pod/go-replacement-pod ) && $5 == :8080 ]]
                printf 'forward\n' >>"$STATE/events"
                exec python3 - "$STATE" "$SCENARIO" <<'PY'
import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

state, scenario = Path(sys.argv[1]), sys.argv[2]

class HealthFixture(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/health":
            self.send_error(404)
            return
        with (state / "events").open("a") as events:
            events.write("smoke\n")
        if scenario == "changed-during-smoke":
            rollout_file = state / "rollout.json"
            rollout = json.loads(rollout_file.read_text())
            rollout["metadata"]["resourceVersion"] = "101"
            rollout["status"]["currentPodHash"] = "replacement"
            rollout["status"]["blueGreen"]["previewSelector"] = "replacement"
            rollout_file.write_text(json.dumps(rollout))
        if scenario == "unreachable-health":
            return  # Close without a response to exercise curl's transport failure.
        self.send_response(503 if scenario in {"failed-health", "deploy-failed-health", "deploy-unready-replaced-paused"} else 200)
        self.end_headers()

with HTTPServer(("127.0.0.1", 0), HealthFixture) as server:
    print(f"Forwarding from 127.0.0.1:{server.server_port} -> 8080", flush=True)
    server.serve_forever()
PY
                ;;
            'patch rollouts.argoproj.io go')
                [[ $4 == --subresource=status && $5 == --type=json && $6 == -p ]]
                printf 'patch\n' >>"$STATE/events"
                rollout=$(<"$STATE/rollout.json")
                if [[ $SCENARIO == race-at-write ]]; then
                    rollout=$(jq -c '.metadata.resourceVersion = "101" | .status.currentPodHash = "replacement"' <<<"$rollout")
                fi
                jq -e --argjson patch "$7" '
                    . as $live | [$patch[] | select(.op == "test")] as $tests
                    | any($tests[]; .path == "/metadata/resourceVersion")
                      and all($tests[]; . as $test | ($live | getpath($test.path[1:] | split("/"))) == $test.value)
                ' <<<"$rollout" >/dev/null || exit 1
                case $(jq -r '.[-1] | [.op, .path] | join(" ")' <<<"$7") in
                    'remove /status/pauseConditions')
                        printf 'promoted\n' >>"$STATE/events"
                        jq --arg scenario "$SCENARIO" '.metadata.resourceVersion = "102" | .status |= (
                            del(.pauseConditions, .controllerPause) |
                            if ($scenario | startswith("deploy-convergence-timeout")) then .phase = "Progressing"
                            else .phase = "Healthy" | .stableRS = "preview" | .blueGreen.activeSelector = "preview" end
                          )' "$STATE/rollout.json" >"$STATE/promoted.json"
                        mv "$STATE/promoted.json" "$STATE/rollout.json"
                        ;;
                    'add /status/abort') printf 'aborted\n' >>"$STATE/events" ;;
                    *) exit 1 ;;
                esac
                ;;
            *) printf 'Unexpected Kubernetes operation: %s %s\n' "$1" "$2" >&2; exit 1 ;;
        esac
        exit
        ;;
    sleep)
        [[ $1 == 5 ]]
        if [[ ${SCENARIO:?} == deploy-unready-replaced* || $SCENARIO == deploy-convergence-timeout-replaced ]]; then
            jq '.metadata.resourceVersion = "101" | .status.currentPodHash = "replacement" | .status.blueGreen.previewSelector = "replacement"' \
                "${STATE:?}/rollout.json" >"$STATE/changed.json"
            mv "$STATE/changed.json" "$STATE/rollout.json"
        fi
        exit
        ;;
esac

test_file=$(realpath "$0")
root=$(dirname "$test_file")/../..
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
ln -s "$test_file" "$work/kubectl"
ln -s "$test_file" "$work/sleep"
export PATH="$work:$PATH"
export STATE="$work"

run_case() {
    local scenario=$1 expected_exit=$2 expected_events=$3 actual_exit=0
    local -a input=(reload preview)
    case "$scenario" in
        deploy*) input=(deploy "$image") ;;
        stale-dispatch) input=(reload stale) ;;
        invalid-input) input=(reload $'preview\nunrelated') ;;
    esac
    jq -nc --arg key "$reload_key" --arg image "$image" '{
        metadata:{uid:"rollout-uid",generation:7,resourceVersion:"100"},
        spec:{strategy:{blueGreen:{activeService:"go",previewService:"go-preview",autoPromotionEnabled:false}},
              template:{metadata:{annotations:{($key):"{\"kind\":\"ConfigMap\",\"name\":\"synthetic-config\",\"hash\":\"changed\"}"}},
                        spec:{containers:[{name:"go",image:$image}]}}},
        status:{phase:"Paused",observedGeneration:"7",stableRS:"stable",currentPodHash:"preview",controllerPause:true,
                pauseConditions:[{reason:"BlueGreenPause",startTime:"2026-01-01T00:00:00Z"}],
                blueGreen:{activeSelector:"stable",previewSelector:"preview"}}}' >"$STATE/rollout.json"
    if [[ $scenario == replay ]]; then
        SCENARIO=configmap-reload bash "$root/scripts/staging-bluegreen.sh" "${input[@]}" >"$STATE/prerequisite.log" 2>&1 \
            || { more "$STATE/prerequisite.log" >&2; return 1; }
    fi
    : >"$STATE/events"
    SCENARIO="$scenario" timeout 30s bash "$root/scripts/staging-bluegreen.sh" "${input[@]}" >"$STATE/run.log" 2>&1 || actual_exit=$?
    if [[ $actual_exit != "$expected_exit" || $(<"$STATE/events") != "$expected_events" ]]; then
        printf 'FAIL %s: exit=%s, events=%q\n%s\n' "$scenario" "$actual_exit" "$(<"$STATE/events")" "$(<"$STATE/run.log")" >&2
        return 1
    fi
    printf 'PASS %s\n' "$scenario"
}

run_case configmap-reload 0 $'forward\nsmoke\npatch\npromoted'
run_case configmap-reloaded-again 0 $'forward\nsmoke\npatch\npromoted'
run_case deploy 0 $'forward\nsmoke\npatch\npromoted'
run_case deploy-failed-health 1 $'forward\nsmoke\npatch\naborted'
run_case deploy-unready 1 $'patch\naborted'
run_case deploy-unready-replaced 1 ''
run_case deploy-unready-replaced-paused 1 ''
run_case deploy-convergence-timeout 1 $'forward\nsmoke\npatch\npromoted\npatch\naborted'
run_case deploy-convergence-timeout-replaced 1 $'forward\nsmoke\npatch\npromoted'
for invalid in invalid-input stale-dispatch missing-digest different-init other-change no-annotation-change annotation-mismatch foreign-owner not-paused unobserved replay; do
    run_case "$invalid" 1 ''
done
for changed in changed-during-smoke replaced-pod failed-health unreachable-health api-unavailable; do
    run_case "$changed" 1 $'forward\nsmoke'
done
run_case race-at-write 1 $'forward\nsmoke\npatch'
