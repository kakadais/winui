// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const pipeName = `\\.\pipe\WinUIBridge`

func run(args []string) reply {
	if len(args) != 1 {
		return failure(errors.New("expected request or desktop"))
	}
	// Neither a broken SSH connection nor a missing desktop may leave a listener.
	timer := time.AfterFunc(70*time.Second, func() { os.Exit(124) })
	defer timer.Stop()
	switch args[0] {
	case "request":
		var req []string
		err := readJSON(os.Stdin, maxRequest, &req)
		if err == nil {
			err = validate(req)
		}
		var r reply
		if err != nil {
			r = failure(err)
		} else {
			r = dispatch(req)
		}
		if err = json.NewEncoder(os.Stdout).Encode(r); err != nil {
			return failure(err)
		}
		return reply{}
	case "desktop":
		if err := desktop(); err != nil {
			return failure(err)
		}
		return reply{}
	}
	return failure(errors.New("invalid entry point"))
}

func dispatch(req []string) reply {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return failure(err)
	}
	// Only this user's local processes can open the short-lived pipe.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return failure(err)
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	name, _ := windows.UTF16PtrFromString(pipeName)
	h, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 65536, 65536, 0, &attrs)
	if err != nil {
		return failure(fmt.Errorf("desktop busy or pipe unavailable: %w", err))
	}
	pipe := os.NewFile(uintptr(h), pipeName)
	defer pipe.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return failure(err)
	}
	if err = exec.CommandContext(ctx, filepath.Join(system, "schtasks.exe"), "/Run", "/TN", "WinUIBridge").Run(); err != nil {
		return failure(fmt.Errorf("check task WinUIBridge and Windows logon: %w", err))
	}
	connected := make(chan error, 1)
	go func() { connected <- windows.ConnectNamedPipe(h, nil) }()
	select {
	case err = <-connected:
		if err != nil && err != windows.ERROR_PIPE_CONNECTED {
			return failure(err)
		}
	case <-time.After(9 * time.Second):
		return failure(errors.New("no desktop worker; check Windows login and WinUIBridge"))
	}
	var pid, session uint32
	if windows.GetNamedPipeClientProcessId(h, &pid) != nil || windows.ProcessIdToSessionId(pid, &session) != nil ||
		session == 0 || session != windows.WTSGetActiveConsoleSessionId() {
		return failure(errors.New("no active console session"))
	}
	if err = json.NewEncoder(pipe).Encode(req); err != nil {
		return failure(err)
	}
	var r reply
	if err = json.NewDecoder(io.LimitReader(pipe, maxReply)).Decode(&r); err != nil {
		return failure(fmt.Errorf("desktop reply incomplete. Check the target state before continuing: %w", err))
	}
	return r
}

func desktop() error {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return err
	}
	if session == 0 || session != windows.WTSGetActiveConsoleSessionId() || windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("requires a non-elevated, active console session")
	}
	name, _ := windows.UTF16PtrFromString(pipeName)
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return err
	}
	pipe := os.NewFile(uintptr(h), pipeName)
	defer pipe.Close()
	var pid, other uint32
	if windows.GetNamedPipeServerProcessId(h, &pid) != nil || windows.ProcessIdToSessionId(pid, &other) != nil || other != 0 {
		return errors.New("expected the SSH session")
	}
	var req []string
	if err = json.NewDecoder(io.LimitReader(pipe, maxRequest+1)).Decode(&req); err != nil {
		return err
	}
	if err = validate(req); err != nil {
		return err
	}
	return json.NewEncoder(pipe).Encode(perform(req, session))
}

func perform(args []string, session uint32) reply {
	exe, err := os.Executable()
	if err != nil {
		return failure(err)
	}
	cli := filepath.Join(filepath.Dir(filepath.Dir(exe)), "WinAppCLI", "winapp.exe")
	dir, err := os.MkdirTemp("", "WinUIBridge-")
	if err != nil {
		return failure(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	execute := func(ctx context.Context, step []string) reply {
		return runCLI(ctx, cli, dir, step, session)
	}
	if args[0] == "batch" {
		plan, err := parseBatch(args)
		if err != nil {
			return failure(err)
		}
		return runBatch(ctx, plan, func(pid uint32, hwnd uintptr) error {
			var owner, current uint32
			tid, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &owner)
			if err != nil || tid == 0 || owner != pid {
				return errors.New("window is gone or PID does not match HWND. Check list-windows")
			}
			if windows.ProcessIdToSessionId(owner, &current) != nil || current != session || windows.WTSGetActiveConsoleSessionId() != session {
				return errors.New("target is outside the active console session")
			}
			return nil
		}, execute)
	}
	return execute(ctx, args)
}

func runCLI(ctx context.Context, cli, dir string, args []string, session uint32) reply {
	cliArgs := append([]string{"ui"}, args...)
	pngPath := filepath.Join(dir, "window.png")
	switch args[0] {
	case "--doctor":
		cliArgs = []string{"--version"}
	case "screenshot":
		cliArgs = append(cliArgs, "-o", pngPath)
	}
	cmd := exec.CommandContext(ctx, cli, cliArgs...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "WINAPP_CLI_TELEMETRY_OPTOUT=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return failure(fmt.Errorf("result unknown (%w). Check the target state before continuing", ctx.Err()))
	}
	if cmd.ProcessState == nil {
		return failure(err)
	}
	r := reply{Code: cmd.ProcessState.ExitCode(), Out: stdout.Bytes(), Err: stderr.Bytes()}
	if r.Code != 0 {
		return r
	}
	if args[0] == "--doctor" {
		r.Out = []byte(fmt.Sprintf("WinApp CLI %s, active console session %d, standard user\n", strings.TrimSpace(stdout.String()), session))
	}
	if args[0] == "screenshot" {
		f, err := os.Open(pngPath)
		if err != nil {
			return failure(err)
		}
		defer f.Close()
		r.Image, err = io.ReadAll(io.LimitReader(f, 32<<20))
		if err != nil {
			return failure(err)
		}
		if len(r.Image) == 32<<20 {
			return failure(errors.New("screenshot too large"))
		}
		r.Out = nil
	}
	return r
}
