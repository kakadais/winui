// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"golang.org/x/sys/unix"
)

// Configure addresses, keys, jump hosts and login names in OpenSSH.
// Restrict the CLI to one positional SSH alias, never an option or URI.
var hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,252}$`)

type connection struct {
	alias string
	fresh bool
}

func options(args []string, host string) (connection, []string, error) {
	c := connection{alias: host}
	seenHost := false
	for len(args) > 0 {
		switch args[0] {
		case "--host":
			if len(args) < 2 || seenHost {
				return c, nil, errors.New("expected one --host <SSH-alias>")
			}
			c.alias, seenHost, args = args[1], true, args[2:]
		case "--fresh":
			if c.fresh {
				return c, nil, errors.New("duplicate --fresh")
			}
			c.fresh, args = true, args[1:]
		default:
			if args[0] == "--help" {
				return c, args, nil
			}
			if !hostPattern.MatchString(c.alias) {
				return c, nil, errors.New("set WINUI_HOST or use --host with an OpenSSH alias")
			}
			return c, args, nil
		}
	}
	return c, args, nil
}

func run(args []string) reply {
	c, rest, err := options(args, os.Getenv("WINUI_HOST"))
	if err != nil {
		return failure(err)
	}
	if len(rest) == 1 && rest[0] == "--disconnect" && !c.fresh {
		return c.remote(nil)
	}
	return clientInput(rest, os.Stdin, c.remote)
}

func clientInput(args []string, stdin io.Reader, call func([]string) reply) reply {
	if len(args) > 0 && args[0] == "batch" {
		if _, _, err := batchTarget(args); err != nil {
			return failure(err)
		}
		data, err := io.ReadAll(io.LimitReader(stdin, maxRequest+1))
		if err != nil {
			return failure(err)
		}
		if len(data) > maxRequest {
			return failure(errors.New("batch too large"))
		}
		args = append(args, string(data))
	}
	return client(args, call)
}

// Use a private namespace for this tool only. A nonblocking directory lock
// also prevents competing masters and disconnects during an active request.
func acquire(dir string) (*os.File, error) {
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil || int(st.Uid) != os.Geteuid() || st.Mode&0777 != 0700 {
		unix.Close(fd)
		return nil, errors.New("expected an owner-only ~/.ssh/winui-mux directory (0700)")
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("another winui request is active or lock unavailable: %w", err)
	}
	return os.NewFile(uintptr(fd), dir), nil
}

func (c connection) sshArgs(dir string, disconnect bool) []string {
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "UpdateHostKeys=no", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes",
		"-o", "ConnectTimeout=8", "-o", "ConnectionAttempts=1",
		"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2"}
	if c.fresh {
		args = append(args, "-o", "ControlMaster=no", "-o", "ControlPath=none")
	} else {
		// An alias may have its own host key and identity despite the same endpoint.
		domain := sha256.Sum256([]byte(c.alias))
		args = append(args, "-S", filepath.Join(dir, fmt.Sprintf("%x-%%C", domain[:5])))
		if disconnect {
			return append(args, "-O", "exit", c.alias)
		}
		args = append(args, "-o", "ControlMaster=auto", "-o", "ControlPersist=15s")
	}
	return append(args, c.alias, "AppData/Local/Programs/WinUIBridge/winui.exe request")
}

func (c connection) remote(args []string) reply {
	req, err := json.Marshal(args)
	if err != nil || len(req) > maxRequest {
		return failure(errors.New("invalid or oversized request (64 KiB on the wire)"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return failure(err)
	}
	dir := filepath.Join(home, ".ssh", "winui-mux")
	lock, err := acquire(dir)
	if err != nil {
		return failure(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", c.sshArgs(dir, args == nil)...)
	cmd.Stderr = os.Stderr
	if args == nil {
		if err := cmd.Run(); err != nil {
			return failure(fmt.Errorf("disconnect failed (the connection may already be closed): %w", err))
		}
		return reply{}
	}
	cmd.Stdin = bytes.NewReader(req)
	return exchange(cmd)
}

// Never start a second SSH command after a failed or ambiguous delivery.
func exchange(cmd *exec.Cmd) reply {
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return failure(err)
	}
	if err = cmd.Start(); err != nil {
		return failure(err)
	}
	var r reply
	err = readJSON(pipe, maxReply, &r)
	pipe.Close()
	if e := cmd.Wait(); e != nil {
		err = fmt.Errorf("SSH transport: %w", e)
	}
	if err != nil {
		return failure(fmt.Errorf("result unknown, not retried. Check the target state before continuing: %w", err))
	}
	return r
}
