#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
port="$(docker compose config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["app"]["ports"][0]["published"])')"
curl --fail --silent --show-error "http://127.0.0.1:$port/health/live"
curl --fail --silent --show-error "http://127.0.0.1:$port/health/ready"
# Authentication rejection must work even while dependencies are healthy.
status="$(curl --silent --output /dev/null --write-out '%{http_code}' -H 'Content-Type: application/json' --data '{"update_id":1}' "http://127.0.0.1:$port/telegram/webhook")"
[[ "$status" == 401 || "$status" == 403 ]]
python3 - <<'PY'
import json, subprocess
cfg=json.loads(subprocess.check_output(['docker','compose','config','--format','json']))
assert set(cfg['services']) == {'app','postgres','redis'}
for name in ('postgres','redis'):
    assert not cfg['services'][name].get('ports'), name + ' publicly published'
for binding in cfg['services']['app']['ports']:
    assert binding['host_ip'] == '127.0.0.1'
assert cfg['networks']['tgm-backend']['internal'] is True
print('Smoke passed: health, webhook authentication, three-service topology, private databases, loopback application.')
PY
