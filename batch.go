// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Keep the existing []string protocol for single commands. A batch is one
// request, with one target pair and the original JSON input in its last field.
type batchPlan struct {
	PID   uint32
	HWND  uintptr
	Steps [][]string
}

const maxSteps = 16
const maxBatchOutput = 4 << 20

func batchTarget(args []string) (uint32, uintptr, error) {
	bad := errors.New("batch requires -a <numeric PID> and -w <HWND> with JSON steps on stdin")
	if len(args) != 5 || args[0] != "batch" {
		return 0, 0, bad
	}
	var pid, hwnd uint64
	for i := 1; i < 5; i += 2 {
		s := args[i+1]
		var err error
		switch args[i] {
		case "-a", "--app":
			pid, err = strconv.ParseUint(s, 10, 32)
		case "-w", "--window":
			base := 10
			if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
				s, base = s[2:], 16
			}
			hwnd, err = strconv.ParseUint(s, base, strconv.IntSize)
		default:
			return 0, 0, bad
		}
		if err != nil {
			return 0, 0, bad
		}
	}
	if pid == 0 || hwnd == 0 {
		return 0, 0, bad
	}
	return uint32(pid), uintptr(hwnd), nil
}

func parseBatch(args []string) (batchPlan, error) {
	var plan batchPlan
	if len(args) != 6 {
		return plan, errors.New("invalid batch request")
	}
	pid, hwnd, err := batchTarget(args[:5])
	if err != nil {
		return plan, err
	}
	plan.PID, plan.HWND = pid, hwnd
	// Decode as any so that a JSON null can never silently clear a textbox.
	var steps [][]any
	if !utf8.ValidString(args[5]) || json.Unmarshal([]byte(args[5]), &steps) != nil || len(steps) == 0 || len(steps) > maxSteps {
		return plan, fmt.Errorf("expected a JSON array of 1-%d argument arrays", maxSteps)
	}
	for i, raw := range steps {
		step, err := batchStep(raw)
		if err != nil {
			return plan, fmt.Errorf("batch step %d: %w", i+1, err)
		}
		// The CLI accepts one target. Verify the owning PID on Windows before
		// every call and pass only that exact HWND to WinApp CLI.
		plan.Steps = append(plan.Steps, append(step, "-w", fmt.Sprintf("0x%X", hwnd)))
	}
	return plan, nil
}

// Use a small, positional grammar. No focus-dependent input, target switches,
// file options, nested batches or arbitrary forwarding of CLI options.
func batchStep(raw []any) ([]string, error) {
	bad := errors.New("invalid arguments (see winui --help)")
	if len(raw) == 0 || len(raw) > 5 {
		return nil, bad
	}
	step := make([]string, len(raw))
	for i, val := range raw {
		s, ok := val.(string)
		if !ok || strings.ContainsRune(s, 0) {
			return nil, bad
		}
		step[i] = s
	}
	pos := step
	if pos[len(pos)-1] == "--json" {
		pos = pos[:len(pos)-1]
	}
	switch step[0] {
	case "inspect":
		if len(pos) > 2 {
			return nil, bad
		}
	case "get-value", "invoke":
		if len(pos) != 2 {
			return nil, bad
		}
	case "set-value":
		if len(pos) != 3 {
			return nil, bad
		}
	case "get-property":
		if len(pos) == 4 && pos[2] == "--property" && strings.TrimSpace(pos[3]) != "" && !strings.HasPrefix(pos[3], "-") {
			pos = pos[:2]
		} else if len(pos) != 2 {
			return nil, bad
		}
	default:
		return nil, errors.New("unsupported batch action (see winui --help)")
	}
	for i, s := range pos {
		if strings.HasPrefix(strings.TrimSpace(s), "-") || (i == 1 && strings.TrimSpace(s) == "") {
			return nil, bad
		}
	}
	return step, nil
}

type stepResult struct {
	Step      int    `json:"step"`
	Action    string `json:"action"`
	Code      int    `json:"code"`
	Stdout    string `json:"stdout,omitempty"`
	Stderr    string `json:"stderr,omitempty"`
	ElapsedMS int64  `json:"elapsedMs"`
}

type batchResult struct {
	PID   uint32       `json:"pid"`
	HWND  string       `json:"hwnd"`
	Total int          `json:"total"`
	Steps []stepResult `json:"steps"`
}

func runBatch(ctx context.Context, plan batchPlan, check func(uint32, uintptr) error, execute func(context.Context, []string) reply) reply {
	report := batchResult{PID: plan.PID, HWND: fmt.Sprintf("0x%X", plan.HWND), Total: len(plan.Steps)}
	left := maxBatchOutput
	code := 0
	for i, step := range plan.Steps {
		start := time.Now()
		var r reply
		if err := ctx.Err(); err != nil {
			r = failure(fmt.Errorf("not run: %w", err))
		} else if err := check(plan.PID, plan.HWND); err != nil {
			r = failure(fmt.Errorf("not run: %w", err))
		} else {
			r = execute(ctx, step)
			left -= len(r.Out) + len(r.Err)
			if left < 0 {
				r = failure(errors.New("batch output exceeded 4 MiB. Check the target state before continuing"))
			}
		}
		report.Steps = append(report.Steps, stepResult{Step: i + 1, Action: step[0], Code: r.Code, Stdout: string(r.Out), Stderr: string(r.Err), ElapsedMS: time.Since(start).Milliseconds()})
		if r.Code != 0 {
			code = r.Code
			break
		}
	}
	b, err := json.Marshal(report)
	if err != nil {
		return failure(err)
	}
	return reply{Code: code, Out: append(b, '\n')}
}
