// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

// winui forwards one scoped UI request (one action or one ordered batch).
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"strings"
)

const usage = `winui [--host <SSH-alias>] [--fresh] <action> [arguments]
Set WINUI_HOST or pass --host before the action. Configure OpenSSH first.
winui --doctor | --disconnect
winui inspect -a <process-or-pid> [--json]
winui list-windows -a <pid> --json
winui get-value|invoke <selector> -a <pid>
winui set-value <selector> <text> -a <pid>
winui screenshot -a <pid> -o <new-local.png>
Use -w <HWND> instead of -a for a single window action.

winui batch -a <pid> -w <hwnd> < steps.json
  printf '%s\n' '[["get-value","Name"],["set-value","Name","demo"],["invoke","Apply"],["get-value","Name"]]' | winui batch -a 1234 -w 0x101
  Both numeric PID and HWND are required. Each step is an argument array:
  inspect [selector] | get-value <selector> | set-value <selector> <text>
  invoke <selector> | get-property <selector> [--property <name>]
  Optional final --json per step. No extra flags or leading "-" in values.
  1-16 steps, 64 KiB wire request, 45s total UI time, 4 MiB output.
  Read stdout JSON steps and exit status. First failure stops the batch.
  Completed actions are not rolled back. Never replay an uncertain change.

Use only on intended, non-sensitive windows. One request at a time.
SSH reuse expires after 15 idle seconds. Prefix a command with --fresh
to bypass reuse, or use winui --disconnect to close the idle connection.
After an error check the UI state, then try winui --fresh --doctor.
See README.md for setup, limits and recovery.`

type reply struct {
	Code            int
	Out, Err, Image []byte
}

// Missing status is not an acknowledgement, even when the connection exited 0.
func (r *reply) UnmarshalJSON(data []byte) error {
	var wire struct {
		Code            *int
		Out, Err, Image []byte
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Code == nil {
		return errors.New("Windows reply has no status")
	}
	*r = reply{Code: *wire.Code, Out: wire.Out, Err: wire.Err, Image: wire.Image}
	return nil
}

const maxRequest = 64 << 10
const maxReply = 48 << 20

func failure(err error) reply {
	return reply{Code: 1, Err: []byte("winui: " + err.Error() + "\n")}
}

// No shell command, global capture, arbitrary output file or remote sandbox.
func validate(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "batch":
		_, err := parseBatch(args)
		return err
	case "--doctor":
		if len(args) == 1 {
			return nil
		}
		return errors.New("unexpected doctor arguments")
	case "inspect", "search", "list-windows", "get-value", "get-property", "invoke", "set-value", "wait-for", "screenshot", "focus", "click", "hover", "drag", "scroll", "scroll-into-view", "send-keys", "touch", "pen":
	default:
		return fmt.Errorf("unsupported action %q", args[0])
	}
	targets := 0
	for i, a := range args {
		if strings.ContainsRune(a, 0) {
			return errors.New("invalid argument")
		}
		key, _, inline := strings.Cut(strings.ToLower(a), "=")
		switch key {
		case "-a", "--app", "-w", "--window":
			if inline || i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "-") {
				return errors.New("expected an explicit target after -a or -w")
			}
			targets++
		case "--on", "--capture-screen", "--output", "-o", "--all", "--":
			return fmt.Errorf("unsupported option %q", key)
		}
	}
	if targets != 1 {
		return errors.New("specify -a <app or PID> or -w <HWND>")
	}
	return nil
}

func readJSON(r io.Reader, max int64, v any) error {
	b, e := io.ReadAll(io.LimitReader(r, max+1))
	if e != nil {
		return e
	}
	if int64(len(b)) > max {
		return errors.New("response or request too large")
	}
	return json.Unmarshal(b, v)
}

// The local path never leaves the Mac. Reserve it before starting remote work.
func client(args []string, call func([]string) reply) reply {
	if len(args) == 0 || args[0] == "--help" {
		return reply{Out: []byte(usage + "\n")}
	}
	var output string
	if args[0] == "screenshot" {
		n := len(args)
		if n < 3 || (args[n-2] != "-o" && args[n-2] != "--output") || !strings.HasSuffix(strings.ToLower(args[n-1]), ".png") {
			return failure(errors.New("screenshot requires a final -o <new-local.png>"))
		}
		output = args[n-1]
		args = args[:n-2]
	}
	if err := validate(args); err != nil {
		return failure(err)
	}
	if output == "" {
		return call(args)
	}
	f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return failure(err)
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(output)
		}
	}()
	result := call(args)
	if result.Code != 0 {
		return result
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(result.Image))
	if err != nil || cfg.Height*cfg.Width > 64<<20 {
		return failure(errors.New("bad image size or format"))
	}
	if _, err = png.Decode(bytes.NewReader(result.Image)); err != nil {
		return failure(err)
	}
	if _, err = f.Write(result.Image); err != nil {
		return failure(err)
	}
	if err = f.Close(); err != nil {
		return failure(err)
	}
	ok = true
	return reply{Out: []byte(fmt.Sprintf("%s (%dx%d)\n", output, cfg.Width, cfg.Height))}
}

func main() {
	r := run(os.Args[1:])
	os.Stdout.Write(r.Out)
	os.Stderr.Write(r.Err)
	os.Exit(r.Code)
}
