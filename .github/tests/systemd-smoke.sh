#!/usr/bin/env bash
set -Eeuo pipefail

wait_ready() {
  for attempt in $(seq 1 120); do
    if systemctl is-active --quiet jeehost.service && curl -fsS --max-time 2 --unix-socket /run/jeehost/control.sock http://localhost/api/v1/status >/tmp/jeehost-status.json; then return; fi
    sleep 0.5
  done
  journalctl -u jeehost.service --no-pager
  return 1
}
wait_new_pid() {
  local old_pid="$1"
  for attempt in $(seq 1 150); do
    local new_pid
    new_pid="$(systemctl show -p MainPID --value jeehost.service)"
    if [[ "$new_pid" != 0 && "$new_pid" != "$old_pid" ]] && systemctl is-active --quiet jeehost.service; then wait_ready; return; fi
    sleep 0.5
  done
  journalctl -u jeehost.service --no-pager
  return 1
}

# No Docker package, daemon or socket exists inside this guest.
test ! -S /var/run/docker.sock
# The runtime directory appears before the system manager's bus is ready.
for attempt in $(seq 1 120); do
  if systemctl show-environment >/dev/null 2>&1; then break; fi
  sleep 0.5
done
systemctl show-environment >/dev/null
chmod +x /opt/jeehost
/opt/jeehost install service --address 127.0.0.1 --port 8181
systemctl is-enabled --quiet jeehost.service
wait_ready
/usr/local/bin/jeehost status
rm /opt/jeehost
systemctl restart jeehost.service
wait_ready
python3 - <<'PY'
import json
s=json.load(open('/tmp/jeehost-status.json'))
assert s['host']['docker']['state']=='absent', s
assert s['host']['supported'], s
assert not s['observation'], s
PY

# Reinstallation from the fixed path preserves the original configuration.
/usr/local/bin/jeehost install service --port 9191
wait_ready
python3 - <<'PY'
import json
assert json.load(open('/etc/jeehost/config.json'))['web']['port']==8181
PY

# Native CLI and browser boundary.
/usr/local/bin/jeehost status
curl -kfsS https://127.0.0.1:8181/ | grep -q 'Connexion à Jeehost'
test "$(curl -ksS -o /dev/null -w '%{http_code}' https://127.0.0.1:8181/api/v1/status)" = 401
test "$(curl -ksS -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' https://127.0.0.1:8181/api/v1/host/time/sync)" = 403

# A corrupt edit retains web access through the last usable config.
cp /etc/jeehost/config.json /tmp/jeehost-config.json
printf '{broken' >/etc/jeehost/config.json
systemctl restart jeehost.service
wait_ready
grep -q '{broken' /etc/jeehost/config.json
cp /tmp/jeehost-config.json /etc/jeehost/config.json

# Unexpected exit, then actual deadlock/freeze: systemd must bring Jeehost back.
old_pid="$(systemctl show -p MainPID --value jeehost.service)"
kill -KILL "$old_pid"
wait_new_pid "$old_pid"
old_pid="$(systemctl show -p MainPID --value jeehost.service)"
kill -STOP "$old_pid"
wait_new_pid "$old_pid"

# Stop remains explicit despite Restart=always; boot enablement remains set.
systemctl stop jeehost.service
if systemctl is-active --quiet jeehost.service; then exit 1; fi
systemctl start jeehost.service
wait_ready
echo 'Systemd smoke tests passed.'
