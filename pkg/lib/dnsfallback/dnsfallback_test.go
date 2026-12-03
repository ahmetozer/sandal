//go:build linux

package dnsfallback

import (
	"os"
	"reflect"
	"testing"
)

func TestHasNameserver(t *testing.T) {
	cases := map[string]bool{
		"":                               false,
		"# nameserver 192.0.2.1\n":       false,
		"search lan\n":                   false,
		"nameserver\n":                   false,
		"nameserver 192.0.2.1\n":         true,
		"search lan\n  nameserver ::1\n": true,
		"options ndots:1\nnameserver 2001:db8::1": true,
	}
	for in, want := range cases {
		if got := HasNameserver([]byte(in)); got != want {
			t.Errorf("HasNameserver(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseList(t *testing.T) {
	got := parseList("192.0.2.1; 198.51.100.1,2001:db8::53\nbogus\n")
	want := []string{"192.0.2.1", "198.51.100.1", "2001:db8::53"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseList = %v, want %v", got, want)
	}
	if got := parseList("\n"); len(got) != 0 {
		t.Errorf("parseList(empty getprop) = %v, want none", got)
	}
}

func TestServersEmptyWithoutGetprop(t *testing.T) {
	if _, err := os.Stat(getpropPath); err == nil {
		t.Skip("running on Android")
	}
	if got := Servers(); len(got) != 0 {
		t.Errorf("Servers = %v, want none: sandal embeds no servers", got)
	}
}

func TestDedup(t *testing.T) {
	got := dedup([]string{"192.0.2.1", "198.51.100.1", "192.0.2.1", "203.0.113.1"})
	want := []string{"192.0.2.1", "198.51.100.1", "203.0.113.1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dedup = %v, want %v", got, want)
	}
}

func TestResolvConf(t *testing.T) {
	got := string(ResolvConf([]string{"192.0.2.1", "2001:db8::53"}))
	if got != "nameserver 192.0.2.1\nnameserver 2001:db8::53\n" {
		t.Errorf("ResolvConf = %q", got)
	}
}
