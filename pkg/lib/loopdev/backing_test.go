//go:build linux

package loopdev

import "testing"

// parseBackingFile must clean the path and report whether the kernel marked the
// backing file "(deleted)" (i.e. it was replaced/unlinked since attach), which
// the reuse lookup uses to refuse reusing a stale mount.
func TestParseBackingFile(t *testing.T) {
	cases := []struct {
		raw         string
		wantPath    string
		wantDeleted bool
	}{
		{"/media/mmcblk0p1/sandal/image/klipper.sq", "/media/mmcblk0p1/sandal/image/klipper.sq", false},
		{"/img/klipper.sq (deleted)", "/img/klipper.sq", true},
		{"/img/./a/../klipper.sq", "/img/klipper.sq", false},
		{"  /img/x.sq  ", "/img/x.sq", false},
		{"", "", false},
		{"   ", "", false},
	}
	for _, tc := range cases {
		path, deleted := parseBackingFile(tc.raw)
		if path != tc.wantPath || deleted != tc.wantDeleted {
			t.Errorf("parseBackingFile(%q) = (%q,%v), want (%q,%v)", tc.raw, path, deleted, tc.wantPath, tc.wantDeleted)
		}
	}
}

func TestParseDevNumber(t *testing.T) {
	cases := []struct {
		in        string
		maj, min  uint32
		wantError bool
	}{
		{"7:27\n", 7, 27, false},
		{"7:216", 7, 216, false},
		{"259:3", 259, 3, false},
		{"", 0, 0, true},
		{"7", 0, 0, true},
		{"x:1", 0, 0, true},
		{"7:y", 0, 0, true},
	}
	for _, tc := range cases {
		maj, min, err := parseDevNumber(tc.in)
		if (err != nil) != tc.wantError || maj != tc.maj || min != tc.min {
			t.Errorf("parseDevNumber(%q) = (%d,%d,%v), want (%d,%d,err=%v)", tc.in, maj, min, err, tc.maj, tc.min, tc.wantError)
		}
	}
}
