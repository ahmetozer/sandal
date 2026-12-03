//go:build linux

// Package dnsfallback supplies DNS servers when the host has no usable
// /etc/resolv.conf. Android is the main case: it has no resolv.conf and
// resolves names through netd, which is not running when the framework is
// stopped, so neither sandal (image pulls) nor containers can resolve names.
package dnsfallback

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

const getpropPath = "/system/bin/getprop"

// HasNameserver reports whether resolv.conf content has a nameserver line.
func HasNameserver(resolv []byte) bool {
	for _, line := range bytes.Split(resolv, []byte("\n")) {
		f := strings.Fields(string(line))
		if len(f) >= 2 && f[0] == "nameserver" {
			return true
		}
	}
	return false
}

// Servers returns Android's net.dns1..4 properties (when getprop exists), in
// order and without duplicates. It is empty elsewhere: sandal embeds no DNS
// servers of its own; use `sandal run -resolv "ip;ip"` to choose them.
func Servers() []string {
	var servers []string
	if _, err := os.Stat(getpropPath); err == nil {
		for _, p := range []string{"net.dns1", "net.dns2", "net.dns3", "net.dns4"} {
			out, err := exec.Command(getpropPath, p).Output()
			if err != nil {
				continue
			}
			servers = append(servers, parseList(string(out))...)
		}
	}
	return dedup(servers)
}

// ResolvConf renders servers as resolv.conf content.
func ResolvConf(servers []string) []byte {
	var b bytes.Buffer
	for _, s := range servers {
		b.WriteString("nameserver " + s + "\n")
	}
	return b.Bytes()
}

// InstallIfNeeded points Go's resolver at Servers() when /etc/resolv.conf is
// missing or has no nameserver and Servers() found any; otherwise it leaves
// the resolver alone.
func InstallIfNeeded() {
	data, _ := os.ReadFile("/etc/resolv.conf")
	if HasNameserver(data) {
		return
	}
	servers := Servers()
	if len(servers) == 0 {
		return
	}
	var next atomic.Uint32
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		// Without resolv.conf Go queries localhost; send each attempt to the
		// next fallback server instead, so a dead one is skipped on retry.
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			i := int(next.Add(1)-1) % len(servers)
			d := net.Dialer{Timeout: 5 * time.Second}
			return d.DialContext(ctx, network, net.JoinHostPort(servers[i], "53"))
		},
	}
}

// parseList splits a ";", "," or whitespace separated list of IP addresses,
// dropping anything that is not an IP.
func parseList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ';' || r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		if net.ParseIP(f) != nil {
			out = append(out, f)
		}
	}
	return out
}

func dedup(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
