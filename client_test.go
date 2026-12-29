// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPrivateLock(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "winui")
	f, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = acquire(dir); err == nil {
		t.Fatal("accepted overlapping work")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
	link := filepath.Join(base, "via-link")
	if err = os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err = acquire(link); err == nil {
		t.Fatal("accepted symlink")
	}
	if err = os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	if _, err = acquire(dir); err == nil {
		t.Fatal("accepted shared control path")
	}
}

func TestSSHOptions(t *testing.T) {
	for _, tc := range []struct{ fresh, stop bool }{{false, false}, {true, false}, {false, true}} {
		c := connection{alias: "windows-test", fresh: tc.fresh}
		a := c.sshArgs("/private", tc.stop)
		for _, want := range []string{"BatchMode=yes", "ControlPath=none", "ConnectionAttempts=1", "StrictHostKeyChecking=yes", "UpdateHostKeys=no", "ForwardAgent=no", "ClearAllForwardings=yes", "windows-test", "ControlMaster=auto", "ControlPersist=15s", "AppData/Local/Programs/WinUIBridge/winui.exe request"} {
			allowed := true
			switch want {
			case "ControlPath=none":
				allowed = tc.fresh
			case "ControlMaster=auto", "ControlPersist=15s":
				allowed = !tc.fresh && !tc.stop
			case "AppData/Local/Programs/WinUIBridge/winui.exe request":
				allowed = !tc.stop
			}
			if slices.Contains(a, want) != allowed {
				t.Fatalf("%s: %q", want, a)
			}
		}
		if !tc.fresh {
			idx := slices.Index(a, "-S")
			if idx < 0 || !strings.HasPrefix(a[idx+1], "/private/") || !strings.HasSuffix(a[idx+1], "-%C") {
				t.Fatal("missing private control path", a)
			}
			other := connection{alias: "another-test"}
			if slices.Contains(other.sshArgs("/private", tc.stop), a[idx+1]) {
				t.Fatal("shared an SSH socket across aliases")
			}
		}
		if tc.stop && !slices.Equal(a[len(a)-3:], []string{"-O", "exit", c.alias}) {
			t.Fatal(a)
		}
	}
}

func TestClientPreflightsEntireBatch(t *testing.T) {
	args := []string{"batch", "-a", "1", "-w", "2"}
	calls := 0
	call := func(a []string) reply {
		calls++
		if len(a) != 6 || a[5] != `[["get-value","box"],["invoke","ok"]]` {
			t.Fatal(a)
		}
		return reply{Code: 4}
	}
	for _, body := range []string{`[["invoke","OK"],["--doctor"]]`, strings.Repeat(" ", maxRequest+1), `[["inspect"]]{}`} {
		r := clientInput(args, strings.NewReader(body), call)
		if r.Code == 0 || calls != 0 {
			t.Fatal("invalid batch dispatched")
		}
	}
	r := clientInput(args, strings.NewReader(`[["get-value","box"],["invoke","ok"]]`), call)
	if r.Code != 4 || calls != 1 {
		t.Fatal("lost failure or repeated batch")
	}
}

func TestLostAcknowledgement(t *testing.T) {
	for _, body := range []string{"", "{", "null", "{}", `{"Out":"b2s="}`, `{"Code":0}{}`, `{"Code":0}`} {
		marker := filepath.Join(t.TempDir(), "calls")
		cmd := exec.Command("/bin/sh", "-c", `printf x >> "$1"; printf '%s' "$2"; exit "$3"`, "stub", marker, body, "0")
		if body == `{"Code":0}` {
			cmd.Args[len(cmd.Args)-1] = "255"
		}
		r := exchange(cmd)
		calls, err := os.ReadFile(marker)
		if err != nil || string(calls) != "x" || r.Code == 0 || !strings.Contains(string(r.Err), "not retried") {
			t.Fatal(err, string(calls), r)
		}
	}
	r := exchange(exec.Command("/usr/bin/printf", "%s", `{"Code":3,"Out":"b2s="}`))
	if r.Code != 3 || string(r.Out) != "ok" {
		t.Fatal(r)
	}
}

func TestHostSelection(t *testing.T) {
	for _, tc := range []struct {
		env   string
		args  []string
		want  string
		fresh bool
	}{
		{"windows-test", []string{"--doctor"}, "windows-test", false},
		{"old", []string{"--host", "qa.lab", "--fresh", "--doctor"}, "qa.lab", true},
		{"", []string{"--fresh", "--host", "qa-2", "--doctor"}, "qa-2", true},
		{"", []string{"--help"}, "", false},
	} {
		c, rest, err := options(tc.args, tc.env)
		if err != nil || c.alias != tc.want || c.fresh != tc.fresh || len(rest) != 1 || rest[0] != tc.args[len(tc.args)-1] {
			t.Fatal(c, rest, err)
		}
	}
	for _, bad := range []string{"", "-config", "user@host", "host:22", "bad\nhost", "a b", "/tmp/path", "host%h", "x;echo", "$HOST", strings.Repeat("a", 254)} {
		if _, _, err := options([]string{"--host", bad, "--doctor"}, "fallback"); err == nil {
			t.Errorf("accepted host %q", bad)
		}
	}
	for _, args := range [][]string{{"--doctor"}, {"--host"}, {"--host", "one", "--host", "two", "--doctor"}, {"--fresh", "--fresh", "--doctor"}} {
		if _, _, err := options(args, ""); err == nil {
			t.Fatal(args)
		}
	}
}
