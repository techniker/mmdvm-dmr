package edge

import "testing"

func TestAPKey(t *testing.T) {
	dir := t.TempDir()
	k, err := loadAPKey(dir)
	if err != nil || len(k) != 12 {
		t.Fatalf("%q %v", k, err)
	}
	if again, _ := loadAPKey(dir); again != k {
		t.Fatal("key changed after a restart")
	}
	if other, _ := loadAPKey(t.TempDir()); other == k {
		t.Fatal("two devices with the same key")
	}
}

func TestALSADeviceNames(t *testing.T) {
	for d, ok := range map[string]bool{"default": true, "plughw:1,0": true, "hw:CARD=Device,DEV=0": true,
		"file:'|id',raw": false, "plug:file": false, "hw:1,0 -x": false} {
		if alsaDevice.MatchString(d) != ok {
			t.Errorf("%q", d)
		}
	}
}
