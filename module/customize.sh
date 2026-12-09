#!/system/bin/sh
[ "$ARCH" = arm64 ] || abort "NearSpot requires arm64."
data=/data/adb/nearspot
mkdir -p "$data" || abort "Cannot create $data"
chmod 0700 "$data"
if [ ! -f "$data/config.conf" ]; then cp "$MODPATH/config.conf.example" "$data/config.conf" || abort "Cannot initialize configuration"; fi
chmod 0600 "$data/config.conf"
[ -f "$MODPATH/bridge.jar" ] || abort "Missing bridge.jar in module archive."
chmod 0755 "$MODPATH/bin/arm64/nearspotd" "$MODPATH"/*.sh
chmod 0644 "$MODPATH/bridge.jar"
if [ -d "$MODPATH/webroot" ]; then
    find "$MODPATH/webroot" -type d -exec chmod 0755 {} +
    find "$MODPATH/webroot" -type f -exec chmod 0644 {} +
fi
ui_print "Pair your phone, reboot, then open NearSpot's WebUI in KernelSU Manager."
ui_print "Or edit $data/config.conf and run the module action to reload."
