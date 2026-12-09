#!/bin/sh
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

set -eu

repo_root=$(unset CDPATH; cd -- "$(dirname -- "$0")/../../.." && pwd)
stack_dir=${OBSERVE_LIVE_STACK_DIR:-"$repo_root/deploy/tofu/stacks/linode"}
var_file=${OBSERVE_LIVE_VAR_FILE:-}
ssh_key=${OBSERVE_LIVE_SSH_KEY:-}

if [ -z "$var_file" ]; then
  echo "OBSERVE_LIVE_VAR_FILE must name an ephemeral Linode stack tfvars file" >&2
  exit 2
fi
if [ -z "${TF_VAR_query_token:-}" ]; then
  echo "TF_VAR_query_token must be supplied by the secret manager" >&2
  exit 2
fi
if [ -z "$ssh_key" ]; then
  echo "OBSERVE_LIVE_SSH_KEY must name the deployment private key" >&2
  exit 2
fi

tofu -chdir="$stack_dir" init -input=false
tofu -chdir="$stack_dir" apply -input=false -auto-approve -var-file="$var_file"

ready_url=$(tofu -chdir="$stack_dir" output -raw readiness_url)
query_url=$(tofu -chdir="$stack_dir" output -raw query_url)
public_ip=$(tofu -chdir="$stack_dir" output -raw public_ip)

if [ "$query_url" = "http://127.0.0.1:8081" ]; then
  echo "live test requires public_query=true in the ephemeral tfvars file" >&2
  exit 2
fi

attempt=0
until curl -fsS --max-time 10 "$ready_url" >/dev/null; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 60 ]; then
    echo "Observe readiness did not become healthy: $ready_url" >&2
    exit 1
  fi
  sleep 5
done

status=$(curl -sS -o /dev/null -w '%{http_code}' "$query_url/v1/stats")
if [ "$status" != "401" ]; then
  echo "unauthenticated Query API returned $status, expected 401" >&2
  exit 1
fi

dsn=$(tofu -chdir="$stack_dir" output -json project_dsns | jq -r 'to_entries[0].value')
project=$(tofu -chdir="$stack_dir" output -json project_dsns | jq -r 'keys[0]')
probe="observe.deployment.canary.$(date +%s)"

cd "$repo_root"
OBSERVE_DSN=$dsn go run ./cli/cmd/observe send metric "$probe" 1 --type gauge --service deployment-test --json >/dev/null
sleep 3
OBSERVE_URL=$query_url OBSERVE_TOKEN=$TF_VAR_query_token \
  go run ./cli/cmd/observe metrics query "$probe" --project "$project" --since 15m --json >/dev/null

ssh -i "$ssh_key" -o BatchMode=yes -o StrictHostKeyChecking=accept-new "root@$public_ip" systemctl restart observe
sleep 5
curl -fsS --max-time 10 "$ready_url" >/dev/null
OBSERVE_URL=$query_url OBSERVE_TOKEN=$TF_VAR_query_token \
  go run ./cli/cmd/observe metrics query "$probe" --project "$project" --since 15m --json >/dev/null

echo "Observe live Linode acceptance test passed: $ready_url"
