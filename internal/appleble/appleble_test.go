package appleble

import (
	"strings"
	"testing"
)

func TestAppendixD7(t *testing.T) {
	k, _ := ParseIRK("ec0234a357c8ad05341010a60a397d9b")
	a, _ := ParseMAC("70:81:94:0D:FB:AA")
	if AH(k, [3]byte(a[:3])) != [3]byte{13, 251, 170} || !ResolveRPA(k, a) || ResolveRPA([16]byte{}, a) {
		t.Fatal("D.7")
	}
	for _, mac := range []string{"70:81:94:0D:FB:AB", "C0:81:94:0D:FB:AA", "00:81:94:0D:FB:AA"} {
		bad, _ := ParseMAC(mac)
		if ResolveRPA(k, bad) {
			t.Fatal(mac)
		}
	}
	ds := ParseBTConfig(strings.NewReader("[aa:bb:cc:dd:ee:ff]\nName = My iPhone\nLE_KEY_PID = 9b7d390aa610103405adc857a33402ec00\n[11:22:33:44:55:66]\nName = Encrypted\nLE_KEY_PID = ENC:not-hex\n"))
	if len(ds) != 2 || !ds[0].HasIRK || ds[0].Name != "My iPhone" || ds[0].IRK != k || !ResolveRPA(ds[0].IRK, a) {
		t.Fatal(ds)
	}
	if ds[1].HasIRK || !ds[1].Encrypted {
		t.Fatal(ds[1])
	}
	irkOnly := NewMatcher([][16]byte{k}, nil, nil, -70, 1)
	eval := irkOnly.Evaluate([]Advertisement{{Address: a, RSSI: -60, ManufacturerData: []byte{0x10, 0x01, 0x05}}})
	if !eval.Matched || eval.MatchKind != MatchIRK || eval.MatchedIRKIndex != 0 {
		t.Fatal(eval)
	}
}

func TestFrameEvaluation(t *testing.T) {
	key, _ := ParseIRK("ec0234a357c8ad05341010a60a397d9b")
	mac, _ := ParseMAC("70:81:94:0D:FB:AA")
	m := NewMatcher([][16]byte{key}, [][6]byte{mac}, []byte{16}, -65, 2)
	ad := Advertisement{Address: mac, RSSI: -80, ManufacturerData: []byte{16, 1, 3, 12, 2}}
	tlvs, complete := ParseContinuityTLVs(ad.ManufacturerData)
	if complete || len(tlvs) != 1 {
		t.Fatal(tlvs)
	}
	ads := []Advertisement{ad}
	for _, r := range []int{127, 1, -65, -62} {
		ad.RSSI = r
		ads = append(ads, ad)
	}
	v := m.Evaluate(ads)
	if !v.Matched || v.HitCount != 2 || v.MatchKind != MatchIdentityMAC || v.BestSeenRSSI != -62 || v.BestQualifyingRSSI != -62 || len(v.ContinuityTypes) != 1 {
		t.Fatal(v)
	}
	v = m.Evaluate(ads[:1])
	if !v.HasSeenTarget || v.BestSeenRSSI != -80 || v.Matched {
		t.Fatal(v)
	}
	ad.ManufacturerData = []byte{12, 0}
	if m.Evaluate([]Advertisement{ad}).HasSeenTarget {
		t.Fatal("wrong type accepted")
	}
}

func TestBTConfigBondedAndKeyStatus(t *testing.T) {
	raw := strings.Join([]string{
		"[aa:bb:cc:dd:ee:01]",
		"Name = IRK Phone",
		"LE_KEY_PID = 9b7d390aa610103405adc857a33402ec00",
		"[aa:bb:cc:dd:ee:02]",
		"Name = Encrypted Phone",
		"LE_KEY_PID = ENC:opaque",
		"[aa:bb:cc:dd:ee:03]",
		"Name = Classic Headset",
		"LinkKey = 0102030405060708090a0b0c0d0e0f10",
		"[aa:bb:cc:dd:ee:04]",
		"Name = LE Key Only",
		"LE_KEY_PENC = 11223344",
		"[aa:bb:cc:dd:ee:05]",
		"Name = Cached Inquiry",
		"DevClass = 5a020c",
		"LinkKey = ",
		"LE_KEY_LENC =",
	}, "\n")
	ds := ParseBTConfig(strings.NewReader(raw))
	if len(ds) != 5 {
		t.Fatalf("got %d devices: %+v", len(ds), ds)
	}
	want := []struct {
		bonded bool
		status KeyStatus
	}{
		{true, KeyStatusIRK},
		{true, KeyStatusEncrypted},
		{true, KeyStatusUnavailable},
		{true, KeyStatusUnavailable},
		{false, KeyStatusUnavailable},
	}
	for i, w := range want {
		if ds[i].Bonded != w.bonded || ds[i].KeyStatus() != w.status {
			t.Fatalf("device %d (%s): got bonded=%t status=%s, want bonded=%t status=%s", i, ds[i].Name, ds[i].Bonded, ds[i].KeyStatus(), w.bonded, w.status)
		}
	}
}
