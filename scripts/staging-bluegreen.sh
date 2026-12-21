#!/usr/bin/env bash
set -euo pipefail

readonly hash_pattern='^[a-z0-9]{1,63}$'
readonly digest_pattern='^[^@[:space:]]+@sha256:[0-9a-f]{64}$'
readonly hash_label=rollouts-pod-template-hash
readonly reload_annotation=reloader.stakater.com/last-reloaded-from
readonly -a kube=(kubectl --context=gke_rj-superapp-staging_us-central1_application -n go)

fail() {
    printf 'Staging BlueGreen: %s\n' "$1" >&2
    exit 1
}

get_rollout() {
    "${kube[@]}" get rollouts.argoproj.io go -o json
}

bluegreen_revision() {
    jq -ecS --arg hash "$1" --arg pattern "$hash_pattern" --arg state "$3" '
        .status as $s | .spec.strategy.blueGreen as $bg
        | select(.metadata.deletionTimestamp == null and (.metadata.uid | length) > 0
                 and $s.observedGeneration == (.metadata.generation | tostring)
                 and $bg.activeService == "go" and $bg.previewService == "go-preview"
                 and $bg.autoPromotionEnabled == false and ($bg.autoPromotionSeconds // 0) == 0
                 and .spec.paused != true and $s.abort != true and $s.promoteFull != true
                 and $s.currentPodHash == $hash and $s.blueGreen.previewSelector == $hash
                 and ($s.stableRS // "" | test($pattern)) and $s.stableRS != $hash
                 and ($s.stableRS == $s.blueGreen.activeSelector or
                      ($state == "converging" and $s.blueGreen.activeSelector == $hash)))
        | select(if $state == "paused" then
            $s.phase == "Paused" and $s.controllerPause == true
            and ($s.pauseConditions // [] | map(.reason)) == ["BlueGreenPause"]
            and ($s.pauseConditions[0].startTime | length) > 0
          else
            ($s.phase == "Progressing" or $s.phase == "Degraded")
            and ($s.pauseConditions | length) == 0
            and ($state == "converging" or $s.controllerPause != true)
          end)
        | {uid: .metadata.uid, generation: .metadata.generation, stable: $s.stableRS,
           preview: $hash, pause: $s.pauseConditions}' <<<"$2"
}

revision_identity() {
    jq -cS 'del(.pause)' <<<"$1"
}

has_go_image() {
    jq -e --arg image "$1" 'any(.spec.containers[]?; .name == "go" and .image == $image)' >/dev/null
}

healthy_revision() {
    jq -e --arg hash "$1" --arg uid "$2" '
        .status as $s | .metadata.uid == $uid and $s.phase == "Healthy"
        and $s.observedGeneration == (.metadata.generation | tostring)
        and $s.currentPodHash == $hash and $s.stableRS == $hash
        and $s.blueGreen.activeSelector == $hash and ($s.pauseConditions | length) == 0
    ' <<<"$3" >/dev/null
}

replica_set() {
    local hash=$1 uid=$2
    "${kube[@]}" get replicasets.apps "go-$hash" -o json | jq -ecS \
        --arg key "$hash_label" --arg hash "$hash" --arg uid "$uid" '
        select(.metadata.deletionTimestamp == null and (.metadata.uid | length) > 0
               and .metadata.labels[$key] == $hash
               and .spec.template.metadata.labels[$key] == $hash
               and .spec.selector.matchLabels[$key] == $hash
               and any(.metadata.ownerReferences[]?; .controller == true and .uid == $uid
                       and .apiVersion == "argoproj.io/v1alpha1" and .kind == "Rollout" and .name == "go"))
        | {uid: .metadata.uid, template: .spec.template}'
}

reload_only() {
    jq -en --argjson stable "$1" --argjson preview "$2" --argjson rollout "$3" \
        --arg hash "$hash_label" --arg key "$reload_annotation" --arg digest "$digest_pattern" '
        def normalise:
            del(.metadata.labels[$hash], .metadata.annotations[$key])
            | if .metadata.annotations == {} then del(.metadata.annotations) else . end;
        def images:
            .spec | [(.containers[], .initContainers[]?, .ephemeralContainers[]?) | .image];
        $stable.template as $s | $preview.template as $p
        | $p.metadata.annotations[$key] as $annotation
        | ($p | images) as $images
        | ($annotation | type == "string" and length > 0)
          and $annotation != $s.metadata.annotations[$key]
          and $annotation == $rollout.spec.template.metadata.annotations[$key]
          and ($images | length > 0 and all(.[]; type == "string" and test($digest)))
          and ($s | images) == $images and ($s | normalise) == ($p | normalise)
        ' >/dev/null
}

ready_pod() {
    jq -ecS --arg key "$hash_label" --arg hash "$preview_hash" --arg uid "$1" '
        (if has("items") then .items else [.] end)
        | map(select(.metadata.deletionTimestamp == null and (.metadata.uid | length) > 0
                     and .metadata.labels[$key] == $hash and .status.phase == "Running"
                     and any(.metadata.ownerReferences[]?; .controller == true and .uid == $uid
                             and .apiVersion == "apps/v1" and .kind == "ReplicaSet" and .name == ("go-" + $hash))
                     and any(.status.conditions[]?; .type == "Ready" and .status == "True")))
        | first(.[]) | {name: .metadata.name, uid: .metadata.uid}'
}

smoke() (
    local pod=$1 line port http_code
    coproc FORWARD { exec "${kube[@]}" port-forward --address=127.0.0.1 --pod-running-timeout=15s "pod/$pod" :8080; }
    local pid=${FORWARD_PID:-} fd=${FORWARD[0]:-}
    [[ -n $pid && -n $fd ]] || return 1
    trap 'kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT

    IFS= read -r -t 30 -u "$fd" line || return 1
    [[ $line =~ ^Forwarding\ from\ 127\.0\.0\.1:([0-9]+)\ -\>\ 8080$ ]] || return 1
    port=${BASH_REMATCH[1]}
    http_code=$(curl --disable --noproxy '*' --max-time 10 -sS -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/health") || return 1
    [[ $http_code == 200 ]]
)

patch_status() {
    local patch
    # Argo's BlueGreen promote removes pauseConditions but leaves controllerPause set.
    # resourceVersion makes that operation conditional on the last validated Rollout read.
    patch=$(jq -ec --argjson operation "$2" '
        .metadata.resourceVersion | select(type == "string" and length > 0)
        | [{op:"test", path:"/metadata/resourceVersion", value:.}, $operation]' <<<"$1") || return 1
    "${kube[@]}" patch rollouts.argoproj.io go --subresource=status --type=json -p "$patch"
}

wait_for_deploy_preview() {
    local rollout hash uid attempt pending candidate='' preview
    for ((attempt=1; attempt<=60; attempt++)); do
        rollout=$(get_rollout) || return 1
        if jq -c '.spec.template' <<<"$rollout" | has_go_image "$1"; then
            hash=$(jq -r '.status.currentPodHash // ""' <<<"$rollout")
            uid=$(jq -r '.metadata.uid' <<<"$rollout")
            if [[ $hash =~ $hash_pattern ]]; then
                if pending=$(bluegreen_revision "$hash" "$rollout" paused); then
                    [[ -z $candidate || $(revision_identity "$candidate") == "$(revision_identity "$pending")" ]] || return 1
                    printf '%s\n' "$rollout"
                    return 0
                fi
                if healthy_revision "$hash" "$uid" "$rollout"; then
                    [[ -z $candidate || $hash == "$(jq -r '.preview' <<<"$candidate")" ]] || return 1
                    printf '%s\n' "$rollout"
                    return 0
                fi
                if pending=$(bluegreen_revision "$hash" "$rollout" unready); then
                    if [[ -n $candidate && $candidate != "$pending" ]]; then
                        printf 'Staging BlueGreen: Deploy revision changed while waiting for its preview.\n' >&2
                        return 1
                    fi
                    candidate=$pending
                    if (( attempt == 60 )); then
                        preview=$(replica_set "$hash" "$uid") || return 1
                        jq -c '.template' <<<"$preview" | has_go_image "$1" || return 1
                        patch_status "$rollout" '{"op":"add","path":"/status/abort","value":true}' >&2 || return 1
                        printf 'Staging BlueGreen: Aborted the unready deploy revision after timeout.\n' >&2
                        return 1
                    fi
                fi
            fi
        fi
        if (( attempt < 60 )); then sleep 5; fi
    done
    return 1
}

wait_for_promotion() {
    local final attempt converging
    for ((attempt=1; attempt<=60; attempt++)); do
        final=$(get_rollout) || return 1
        if healthy_revision "$preview_hash" "$rollout_uid" "$final"; then return 0; fi
        if (( attempt < 60 )); then sleep 5; fi
    done
    if [[ $mode == deploy ]] && converging=$(bluegreen_revision "$preview_hash" "$final" converging) \
        && [[ $(revision_identity "$converging") == "$(revision_identity "$revision")" ]] \
        && [[ $(replica_set "$preview_hash" "$rollout_uid") == "$preview" ]]; then
        patch_status "$final" '{"op":"add","path":"/status/abort","value":true}' || return 1
        printf 'Staging BlueGreen: Aborted the tested deploy revision after convergence timeout.\n' >&2
    fi
    return 1
}

[[ $# == 2 ]] || fail 'Expected: reload <preview_hash> or deploy <image@sha256:digest>.'
mode=$1
case "$mode" in
    reload)
        [[ $2 =~ $hash_pattern ]] || fail 'Invalid preview hash.'
        preview_hash=$2
        rollout=$(get_rollout) || fail 'Could not read Rollout.'
        ;;
    deploy)
        [[ $2 =~ $digest_pattern ]] || fail 'Expected an image with an explicit digest.'
        rollout=$(wait_for_deploy_preview "$2") || fail 'Expected image did not reach a BlueGreen preview.'
        preview_hash=$(jq -er '.status.currentPodHash' <<<"$rollout")
        ;;
    *) fail 'Unknown operation.' ;;
esac

rollout_uid=$(jq -er '.metadata.uid | select(length > 0)' <<<"$rollout") || fail 'Rollout UID is missing.'
revision=''
if [[ $mode == reload ]] || ! healthy_revision "$preview_hash" "$rollout_uid" "$rollout"; then
    revision=$(bluegreen_revision "$preview_hash" "$rollout" paused) || fail 'Expected preview is not in an observed BlueGreenPause.'
fi
preview=$(replica_set "$preview_hash" "$rollout_uid") || fail 'Invalid preview ReplicaSet.'
if [[ $mode == reload ]]; then
    stable_hash=$(jq -r '.stable' <<<"$revision")
    stable=$(replica_set "$stable_hash" "$rollout_uid") || fail 'Invalid stable ReplicaSet.'
    reload_only "$stable" "$preview" "$rollout" || fail 'ReplicaSets differ beyond a Reloader annotation or lack equal digests.'
else
    jq -c '.template' <<<"$preview" | has_go_image "$2" \
        || fail 'Preview ReplicaSet does not contain the deployed image.'
fi

preview_uid=$(jq -r '.uid' <<<"$preview")
pod=$("${kube[@]}" get pods -l "app=go,$hash_label=$preview_hash" -o json | ready_pod "$preview_uid") \
    || fail 'No ready pod owned by the preview ReplicaSet.'
pod_name=$(jq -r '.name' <<<"$pod")
health_ok=true
smoke "$pod_name" || health_ok=false
if [[ $mode == reload && $health_ok == false ]]; then
    fail 'Preview /health failed; no promotion or abort requested.'
fi

latest=$(get_rollout) || fail 'Could not re-read the Rollout after smoke.'
if [[ -z $revision ]]; then
    healthy_revision "$preview_hash" "$rollout_uid" "$latest" || fail 'Active revision changed during smoke.'
else
    latest_revision=$(bluegreen_revision "$preview_hash" "$latest" paused) || fail 'Preview changed during smoke.'
    [[ $latest_revision == "$revision" ]] || fail 'The tested Rollout revision changed during smoke.'
fi
latest_preview=$(replica_set "$preview_hash" "$rollout_uid") || fail 'Could not re-read the preview ReplicaSet.'
[[ $latest_preview == "$preview" ]] || fail 'Preview ReplicaSet changed during smoke.'
if [[ $mode == reload ]]; then
    latest_stable=$(replica_set "$stable_hash" "$rollout_uid") || fail 'Could not re-read the stable ReplicaSet.'
    if [[ $latest_stable != "$stable" ]] || ! reload_only "$latest_stable" "$latest_preview" "$latest"; then
        fail 'Reload comparison changed during smoke.'
    fi
fi

if [[ $health_ok == false ]]; then
    if [[ -n $revision ]]; then
        patch_status "$latest" '{"op":"add","path":"/status/abort","value":true}' || fail 'Deploy smoke failed and conditional abort was refused.'
    fi
    fail 'Deploy preview /health failed.'
fi
latest_pod=$("${kube[@]}" get pod "$pod_name" -o json | ready_pod "$preview_uid") || fail 'Tested pod is no longer ready.'
[[ $latest_pod == "$pod" ]] || fail 'Tested pod was replaced during smoke.'

if [[ -n $revision ]]; then
    patch_status "$latest" '{"op":"remove","path":"/status/pauseConditions"}' || fail 'Conditional promotion was refused; not retrying a stale smoke.'
    wait_for_promotion || fail 'Promotion did not converge to the tested hash.'
fi
printf 'Staging BlueGreen: /health passed and tested hash %s is active and Healthy.\n' "$preview_hash"
