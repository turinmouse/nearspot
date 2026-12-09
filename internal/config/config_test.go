package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestParse(t *testing.T) {
	def := Default()
	if !def.AutoHotspot || def.StopHotspotOnWifi {
		t.Fatal(def)
	}
	c, e := Parse(strings.NewReader("; comment\nidentity_macs = 'AA-BB-CC-DD-EE-FF'\nconfirm_hits=3\nauto_hotspot=false\nstop_hotspot_on_wifi=true"))
	if e != nil || !c.HasTargets() || c.ConfirmHits != 3 || c.AutoHotspot || !c.StopHotspotOnWifi {
		t.Fatal(c, e)
	}
	for _, v := range []string{"unknown=foo", "irks=00000000000000000000000000000000", "identity_macs=FFFFFFFFFFFF", "backoff_seconds=5,2", "backoff_seconds=", "confirm_hits=0", "debug=maybe", "auto_hotspot=nope", "stop_hotspot_on_wifi=nope", "scanner_uid=1"} {
		if _, e := Parse(strings.NewReader(v)); e == nil {
			t.Fatal(v)
		}
	}
	c, e = Parse(strings.NewReader(""))
	if e != nil || c.ValidateForRun() == nil || !c.AutoHotspot || c.StopHotspotOnWifi {
		t.Fatal(c, e)
	}
}

func TestUpdateFilePreservesAndDeduplicates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.conf")
	initial := strings.Join([]string{
		"# header comment",
		"; irks=ignored",
		"",
		"irks = ec0234a357c8ad05341010a60a397d9b",
		"confirm_hits=4",
		"  irks=11111111111111111111111111111111",
		"auto_hotspot = true",
		"debug=true",
		"auto_hotspot=false",
	}, "\n")
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	newIRK := "22222222222222222222222222222222"
	newMAC := "AA:BB:CC:DD:EE:FF"
	autoOff := false
	stopOn := true
	cfg, err := UpdateFile(path, Patch{
		IRKs:              &newIRK,
		IdentityMACs:      &newMAC,
		AutoHotspot:       &autoOff,
		StopHotspotOnWifi: &stopOn,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfirmHits != 4 || !cfg.Debug || cfg.AutoHotspot || !cfg.StopHotspotOnWifi || len(cfg.IRKs) != 1 || len(cfg.IdentityMACs) != 1 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"# header comment",
		"; irks=ignored",
		"",
		"irks=22222222222222222222222222222222",
		"confirm_hits=4",
		"auto_hotspot=false",
		"debug=true",
		"identity_macs=AA:BB:CC:DD:EE:FF",
		"stop_hotspot_on_wifi=true",
		"",
	}, "\n")
	if string(got) != want {
		t.Fatalf("got:\n%q\nwant:\n%q", string(got), want)
	}
}

func TestUpdateFileCreatesMissingAndRejectsInvalid(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "config.conf")
	stopOn := true
	cfg, err := UpdateFile(path, Patch{StopHotspotOnWifi: &stopOn})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AutoHotspot || !cfg.StopHotspotOnWifi {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("stat %v err %v", st, err)
	}
	before, _ := os.ReadFile(path)

	badIRK := "not-an-irk"
	if _, err := UpdateFile(path, Patch{IRKs: &badIRK}); err == nil {
		t.Fatal("expected error for invalid IRK")
	}
	multiline := "AA:BB:CC:DD:EE:FF\ndebug=true"
	if _, err := UpdateFile(path, Patch{IdentityMACs: &multiline}); err == nil {
		t.Fatal("expected error for multiline patch")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatalf("file mutated on error: %q -> %q", string(before), string(after))
	}

	corrupt := "unknown_key=123\n"
	if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
		t.Fatal(err)
	}
	autoOff := false
	if _, err := UpdateFile(path, Patch{AutoHotspot: &autoOff}); err == nil {
		t.Fatal("expected error on corrupt existing file")
	}
	afterCorrupt, _ := os.ReadFile(path)
	if string(afterCorrupt) != corrupt {
		t.Fatalf("corrupt file mutated: %q", string(afterCorrupt))
	}
}

func TestUpdateFileSerializesConcurrentWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.conf")
	autoOff := false
	stopOn := true
	mac := "AA:BB:CC:DD:EE:FF"
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for _, p := range []Patch{
		{AutoHotspot: &autoOff},
		{StopHotspotOnWifi: &stopOn},
		{IdentityMACs: &mac},
	} {
		wg.Add(1)
		go func(patch Patch) {
			defer wg.Done()
			if _, err := UpdateFile(path, patch); err != nil {
				errs <- err
			}
		}(p)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AutoHotspot || !cfg.StopHotspotOnWifi || len(cfg.IdentityMACs) != 1 {
		t.Fatalf("lost concurrent update: %+v", cfg)
	}
}
