package android

import (
	"context"
	"errors"
	"nearspot/internal/state"
	"os/exec"
	"strings"
	"time"
)

type System struct{}

func (System) Inspect(ctx context.Context) (state.EnvSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	run := func(name string, args ...string) (string, error) {
		b, e := exec.CommandContext(ctx, "/system/bin/"+name, args...).Output()
		return string(b), e
	}
	w, we := run("cmd", "wifi", "status")
	var conn string
	if !strings.Contains(strings.ToLower(w), "wifi is connected to") && !strings.Contains(strings.ToLower(w), "wifi is not connected") && !strings.Contains(strings.ToLower(w), "wifi is disabled") {
		conn, we = run("dumpsys", "connectivity")
	}
	t, te := run("dumpsys", "tethering")
	var ap string
	if !ParseHotspotActive(t, "") {
		var ae error
		ap, ae = run("dumpsys", "wifi")
		if te != nil {
			te = ae
		}
	}
	b, be := run("dumpsys", "bluetooth_manager")
	var on string
	if !btOn.MatchString(b) && !btOff.MatchString(b) {
		on, be = run("settings", "get", "global", "bluetooth_on")
	}
	return state.EnvSnapshot{WifiConnected: ParseWifiConnected(w, conn), HotspotActive: ParseHotspotActive(t, ap), BluetoothEnabled: ParseBluetoothEnabled(on, b)}, errors.Join(we, te, be, ctx.Err())
}
