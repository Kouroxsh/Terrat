package pty

import (
	"strings"
	"testing"
)

func TestSSHDestination(t *testing.T) {
	for s, want := range map[string]string{
		"-A -p 2222 -J jump -i /tmp/key alice@prod-01 uptime": "alice@prod-01",
		"-vlbob -o BatchMode=yes staging":                     "bob@staging",
		"-- dev":                                              "dev", "-p": "", "-N -L 80:local:8080 db": "db",
		"ssh://root@box:2222": "root@box:2222", "foo\x1bbar": "", "-F path -l sam [::1]": "sam@[::1]",
	} {
		if got := sshDestination(strings.Fields(s)); got != want {
			t.Errorf("%q => %q want %q", s, got, want)
		}
	}
}
