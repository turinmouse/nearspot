#!/system/bin/sh
MODDIR=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
bin="$MODDIR/bin/arm64/nearspotd"
data=/data/adb/nearspot
"$bin" status
if [ ! -f "$data/config.conf" ] || ! awk -F= '/^[[:space:]]*(irks|identity_macs)[[:space:]]*=/ {v=$2;gsub(/[[:space:]"\047]/,"",v);if(length(v)) found=1} END {exit !found}' "$data/config.conf"; then
    "$bin" discover-irk
fi
pid=$(cat "$data/daemon.lock" 2>/dev/null || true)
case "$pid" in ''|*[!0-9]*) exit 0;; esac
exe=$(readlink "/proc/$pid/exe" 2>/dev/null || true)
case "$exe" in
    "$bin"|"$bin (deleted)")
        kill -USR1 "$pid"
        sleep 1
        "$bin" status
        ;;
esac
