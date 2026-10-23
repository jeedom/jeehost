#!/usr/bin/env bash
set -Eeuo pipefail

wait_ready() {
  for attempt in $(seq 1 120); do
    if systemctl is-active --quiet jeego.service && curl -fsS --max-time 2 --unix-socket /run/jeego/control.sock http://localhost/api/v1/status >/tmp/jeego-status.json; then return; fi
    sleep 0.5
  done
  journalctl -u jeego.service --no-pager
  return 1
}
wait_new_pid() {
  local old_pid="$1"
  for attempt in $(seq 1 150); do
    local new_pid
    new_pid="$(systemctl show -p MainPID --value jeego.service)"
    if [[ "$new_pid" != 0 && "$new_pid" != "$old_pid" ]] && systemctl is-active --quiet jeego.service; then wait_ready; return; fi
    sleep 0.5
  done
  journalctl -u jeego.service --no-pager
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
chmod +x /opt/jeego
/opt/jeego install service --address 127.0.0.1 --port 8181
systemctl is-enabled --quiet jeego.service
wait_ready
/usr/local/bin/jeego status
rm /opt/jeego
systemctl restart jeego.service
wait_ready
python3 - <<'PY'
import json
s=json.load(open('/tmp/jeego-status.json'))
assert s['host']['docker']['state']=='absent', s
assert s['host']['supported'], s
assert not s['observation'], s
PY

# Reinstallation from the fixed path preserves the original configuration.
/usr/local/bin/jeego install service --port 9191
wait_ready
python3 - <<'PY'
import json
assert json.load(open('/etc/jeego/config.json'))['web']['port']==8181
PY

# Native CLI and browser boundary, durable history, simultaneous mutation lock.
/usr/local/bin/jeego diagnostic
curl -kfsS https://127.0.0.1:8181/ | grep -q 'Connexion à Jeego'
test "$(curl -ksS -o /dev/null -w '%{http_code}' https://127.0.0.1:8181/api/v1/status)" = 401
test "$(curl -ksS -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.example' https://127.0.0.1:8181/api/v1/tasks/diagnostic)" = 403

# A corrupt edit retains web access through the last usable config.
cp /etc/jeego/config.json /tmp/jeego-config.json
printf '{broken' >/etc/jeego/config.json
systemctl restart jeego.service
wait_ready
grep -q '{broken' /etc/jeego/config.json
cp /tmp/jeego-config.json /etc/jeego/config.json

# Unexpected exit, then actual deadlock/freeze: systemd must bring Jeego back.
old_pid="$(systemctl show -p MainPID --value jeego.service)"
kill -KILL "$old_pid"
wait_new_pid "$old_pid"
old_pid="$(systemctl show -p MainPID --value jeego.service)"
kill -STOP "$old_pid"
wait_new_pid "$old_pid"

# Stop remains explicit despite Restart=always; boot enablement remains set.
systemctl stop jeego.service
if systemctl is-active --quiet jeego.service; then exit 1; fi
systemctl start jeego.service
wait_ready
echo 'Systemd smoke tests passed.'
