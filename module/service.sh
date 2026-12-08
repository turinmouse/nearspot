#!/system/bin/sh
MODDIR=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
i=0
while [ "$(getprop sys.boot_completed)" != 1 ] && [ "$i" -lt 120 ]; do sleep 2; i=$((i+1)); done
for name in wifi bluetooth_manager; do
    i=0
    while ! service check "$name" | grep -q ': found' && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
done
mkdir -p /data/adb/nearspot
"$MODDIR/bin/arm64/nearspotd" daemon -config /data/adb/nearspot/config.conf </dev/null >/dev/null 2>/data/adb/nearspot/startup.log &
