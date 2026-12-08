package android

import (
	"strings"
	"testing"
	"time"
)

func TestEnvironment(t *testing.T) {
	for _, v := range []string{"Wifi is disabled", "Wifi is not connected"} {
		if ParseWifiConnected(v, "NetworkAgentInfo CONNECTED/CONNECTED Transports: WIFI") {
			t.Fatal(v)
		}
	}
	if !ParseWifiConnected("Wifi is connected to \"home\"", "") || !ParseWifiConnected("", "NetworkAgentInfo CONNECTED/CONNECTED Transports: WIFI") || !ParseWifiConnected("", "NetworkAgentInfo CONNECTED/CONNECTED Transports: CELLULAR|WIFI") {
		t.Fatal("wifi")
	}
	for _, v := range []string{"wlan1", "ap0", "swlan0", "softap0", "wlan2", "wifi", "rndis0", "bt-pan", ""} {
		if ParseHotspotActive("Tethered: ["+v+"]", "") != (v != "" && v != "rndis0" && v != "bt-pan") {
			t.Fatal(v)
		}
	}
	if !ParseHotspotActive("", "SoftApManager\ncurState=StartedState") || !ParseHotspotActive("", "mSoftApState=13") || !ParseHotspotActive("Tethered: []", "SoftApManager\ncurState=StartedState") || !ParseHotspotActive("Tethered: [rndis0]", "mSoftApState=13") || !ParseHotspotActive("Tethered: [rndis0]\nmActiveTetheringRequests:\n  type=TETHERING_WIFI", "") {
		t.Fatal("softap")
	}
	if !ParseBluetoothEnabled("0", "state: BLE_ON") || ParseBluetoothEnabled("1", "state: OFF") || !ParseBluetoothEnabled("2", "") {
		t.Fatal("bluetooth")
	}
}
func TestProtocol(t *testing.T) {
	a, n, e := ParseBridgeScanOutput(strings.NewReader("ADV\tbad\t5\tff\nADV\t010203040506\t-60\t1000\nDONE\t2\n"), time.Now())
	if e != nil || len(a) != 1 || n != 2 {
		t.Fatal(a, n, e)
	}
}

func TestTetheringSections(t *testing.T) {
	for _, s := range []string{"Current tether state:\n  wlan1 - TetheredState - lastError=0", "mActiveTetheringRequests:\n  type=TETHERING_WIFI"} {
		if !ParseHotspotActive(s, "") {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"Current tether state:\n  wlan1 - AvailableState", "mActiveTetheringRequests:\n  type=TETHERING_USB\nHistory:\n  TETHERING_WIFI"} {
		if ParseHotspotActive(s, "") {
			t.Fatal(s)
		}
	}
}

func TestWithClasspathReplacesExisting(t *testing.T) {
	env := withClasspath([]string{"PATH=/bin", "CLASSPATH=/old.jar", "HOME=/root"}, "/new/bridge.jar")
	count := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, "CLASSPATH=") {
			count++
			if entry != "CLASSPATH=/new/bridge.jar" {
				t.Fatal(entry)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 CLASSPATH entry, got %d: %v", count, env)
	}
}
