package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTermShareUnitContent(t *testing.T) {
	acct := serviceAccount{
		user:  "alice",
		group: "users",
		home:  "/home/alice",
		env:   []string{"HOME=/home/alice", "XDG_CONFIG_HOME=/home/alice/.config"},
	}
	unit := termShareUnitContent(acct, "/opt/term share/term-share", "127.0.0.1:7681")

	for _, want := range []string{
		"User=alice\n",
		"Group=users\n",
		`Environment="HOME=/home/alice"` + "\n",
		`Environment="XDG_CONFIG_HOME=/home/alice/.config"` + "\n",
		`ExecStart="/opt/term share/term-share" -serve -addr "127.0.0.1:7681"` + "\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit does not contain %q:\n%s", want, unit)
		}
	}
}

func TestTunnelUnitContent(t *testing.T) {
	acct := serviceAccount{user: "alice", group: "users"}
	unit := tunnelUnitContent(acct, "/usr/bin/cloudflared", "0.0.0.0:7681")

	for _, want := range []string{
		"User=alice\n",
		"Group=users\n",
		`ExecStart="/usr/bin/cloudflared" tunnel --url "http://127.0.0.1:7681"` + "\n",
		"After=network-online.target term-share.service\n",
		"Restart=on-failure\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit does not contain %q:\n%s", want, unit)
		}
	}
}

func TestSystemdQuote(t *testing.T) {
	cases := map[string]string{
		"plain":         `"plain"`,
		"with space":    `"with space"`,
		`100% "quoted"`: `"100%% \"quoted\""`,
		`back\slash`:    `"back\\slash"`,
		`$HOME`:         `"$$HOME"`,
	}
	for in, want := range cases {
		if got := systemdQuote(in); got != want {
			t.Errorf("systemdQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSystemdEnvQuote(t *testing.T) {
	cases := map[string]string{
		"HOME=/home/alice": `"HOME=/home/alice"`,
		"HOME=/home/100%":  `"HOME=/home/100%"`,
	}
	for in, want := range cases {
		if got := systemdEnvQuote(in); got != want {
			t.Errorf("systemdEnvQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:7681", "localhost:1", "[::1]:8080"} {
		if err := validateAddr(addr); err != nil {
			t.Errorf("validateAddr(%q): %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1", ":7681", "host:abc", "host:70000"} {
		if err := validateAddr(addr); err == nil {
			t.Errorf("validateAddr(%q) succeeded, want error", addr)
		}
	}
}

func TestDialAddr(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:7681": "127.0.0.1:7681",
		"[::]:7681":    "127.0.0.1:7681",
		"127.0.0.1:80": "127.0.0.1:80",
		"localhost:80": "localhost:80",
		"broken":       "broken",
	}
	for in, want := range cases {
		if got := dialAddr(in); got != want {
			t.Errorf("dialAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExecStartAddr(t *testing.T) {
	path := filepath.Join(t.TempDir(), "term-share.service")
	content := "[Service]\nExecStart=\"/opt/term share/term-share\" -serve -addr \"127.0.0.1:9000\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := execStartAddr(path); got != "127.0.0.1:9000" {
		t.Errorf("execStartAddr = %q, want %q", got, "127.0.0.1:9000")
	}
	if got := execStartAddr(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Errorf("execStartAddr(missing) = %q, want empty", got)
	}
}
