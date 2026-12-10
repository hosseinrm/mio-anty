#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
port="$(docker compose config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["app"]["ports"][0]["published"])')"
for endpoint in /health/live /healthz /health/ready /readyz /health/dependencies; do
  curl --fail --silent --show-error "http://127.0.0.1:$port$endpoint" >/dev/null
done
metrics_body="$(curl --fail --silent --show-error "http://127.0.0.1:$port/metrics")"
grep -q '^go_goroutines ' <<<"$metrics_body"
# Authentication rejection must work even while dependencies are healthy.
status="$(curl --silent --output /dev/null --write-out '%{http_code}' -H 'Content-Type: application/json' --data '{"update_id":1}' "http://127.0.0.1:$port/telegram/webhook")"
[[ "$status" == 401 || "$status" == 403 ]]
app_cid="$(docker compose ps -q app)"
[[ -n "$app_cid" ]] || { echo 'app container is not running' >&2; exit 1; }
python3 - "$app_cid" <<'PY'
import json, subprocess, sys

cfg = json.loads(subprocess.check_output(['docker', 'compose', 'config', '--format', 'json']))
assert set(cfg['services']) == {'app', 'postgres', 'redis'}
for name in ('postgres', 'redis'):
    assert not cfg['services'][name].get('ports'), name + ' publicly published'
for binding in cfg['services']['app']['ports']:
    assert binding['host_ip'] == '127.0.0.1'
assert cfg['networks']['tgm-backend']['internal'] is True

insp = json.loads(subprocess.check_output(['docker', 'inspect', sys.argv[1]]))[0]
user = insp.get('Config', {}).get('User', '')
assert user and user not in ('0', '0:0', 'root', 'root:root'), f'app container running as root: {user!r}'
assert insp.get('HostConfig', {}).get('ReadonlyRootfs') is True, 'app container rootfs is not read-only'
print('Smoke passed: health/metrics, webhook authentication, non-root read-only app, three-service topology, private databases, loopback application.')
PY

