#!/system/bin/sh
bin=/data/adb/modules/nearspot/bin/arm64/nearspotd
data=/data/adb/nearspot
pid=$(cat "$data/daemon.lock" 2>/dev/null || true)
case "$pid" in ''|*[!0-9]*) pid=0;; esac
exe=$(readlink "/proc/$pid/exe" 2>/dev/null || true)
case "$exe" in
    "$bin"|"$bin (deleted)")
        if [ "$pid" -gt 1 ]; then
            kill -TERM "$pid"
            i=0
            while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 20 ]; do sleep 1; i=$((i+1)); done
            if kill -0 "$pid" 2>/dev/null; then echo 'Daemon still running, retaining data.' >&2; exit 1; fi
        fi
        ;;
esac
rm -rf "$data" /data/local/tmp/nearspot
