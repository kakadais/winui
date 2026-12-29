// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func fixture(body string) []string {
	return []string{"batch", "-a", "2000", "-w", "0x1234", body}
}

func TestBatchPreflight(t *testing.T) {
	for _, args := range [][]string{
		{"batch"}, {"batch", "-a", "1", "-a", "1"}, {"batch", "-a", "12", "-w", "0"},
		{"batch", "-a", "app", "-w", "1"}, {"batch", "-a", "0", "-w", "2"},
		{"batch", "-a", "4294967296", "-w", "2"}, {"batch", "-a", "1", "-w", "0x"},
	} {
		if _, _, err := batchTarget(args); err == nil {
			t.Fatal(args)
		}
	}
	for _, bad := range []string{
		"", "null", "[]", "[[]]", "[null]", "[true]", "[] true", `[["set-value","Name",null]]`,
		`[["invoke","Ok"],["invoke","Ok","--app","other"]]`,
		`[["set-value","Name","-a"]]`, `[["get-value","--on"]]`, `[["invoke","--window=2"]]`,
		`[["invoke",""]]`, `[["inspect","--all"]]`, `[["screenshot"]]`, `[["--doctor"]]`,
		`[["click","Ok"]]`, `[["set-value","Label","a\u0000b"]]`, `[["batch","sub"]]`,
		`[["get-property","x","--property","-w"]]`, `[["invoke","Ok"],["get-value"]]`,
		"[" + strings.Repeat(`["inspect"],`, maxSteps) + `["inspect"]]`,
	} {
		if validate(fixture(bad)) == nil {
			t.Errorf("allowed %s", bad)
		}
	}
	args := []string{"batch", "--window", "4660", "--app", "2000", `[["inspect","--json"],["get-property","Name","--property","IsEnabled","--json"],["set-value","Name","한글 | 1"],["invoke","Ok"]]`}
	p, err := parseBatch(args)
	if err != nil || p.PID != 2000 || p.HWND != 4660 || len(p.Steps) != 4 {
		t.Fatal(p, err)
	}
	for _, s := range p.Steps {
		if !slices.Equal(s[len(s)-2:], []string{"-w", "0x1234"}) {
			t.Fatalf("target changed: %q", s)
		}
	}
}

func TestStopAndReport(t *testing.T) {
	plan, err := parseBatch(fixture(`[["get-value","A"],["set-value","A","text"],["invoke","Ok"]]`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cause                        string
		checks, runs, code, reported int
	}{
		{"success", 3, 3, 0, 3}, {"error", 2, 2, 7, 2}, {"window changed", 2, 1, 1, 2},
		{"canceled", 1, 1, 1, 2}, {"output limit", 2, 2, 1, 2},
	} {
		t.Run(tc.cause, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var checks, runs int
			r := runBatch(ctx, plan, func(pid uint32, h uintptr) error {
				if pid != plan.PID || h != plan.HWND {
					t.Fatal("wrong target")
				}
				checks++
				if tc.cause == "window changed" && checks == 2 {
					return errors.New("changed")
				}
				return nil
			}, func(ctx context.Context, args []string) reply {
				if !slices.Equal(args, plan.Steps[runs]) || runs >= checks {
					t.Fatal("replayed or unordered", args)
				}
				runs++
				if tc.cause == "canceled" {
					cancel()
				}
				if runs == 2 {
					switch tc.cause {
					case "error":
						return reply{Code: 7, Out: []byte("partial"), Err: []byte("missing")}
					case "output limit":
						return reply{Out: make([]byte, maxBatchOutput)}
					}
				}
				return reply{Out: []byte(fmt.Sprint(runs))}
			})
			var b batchResult
			if err := json.Unmarshal(r.Out, &b); err != nil {
				t.Fatal(err)
			}
			if checks != tc.checks || runs != tc.runs || r.Code != tc.code || b.Total != 3 || len(b.Steps) != tc.reported || b.Steps[0].Stdout != "1" {
				t.Fatalf("checks=%d runs=%d result=%+v", checks, runs, b)
			}
			last := b.Steps[len(b.Steps)-1]
			if last.Step != tc.reported || last.Action != plan.Steps[last.Step-1][0] || last.Code != tc.code || (r.Code != 0 && last.Stderr == "") {
				t.Fatal(last)
			}
			if tc.cause == "error" && (last.Stderr != "missing" || last.Stdout != "partial") {
				t.Fatal(last)
			}
		})
	}
}
