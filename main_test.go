// Copyright (C) 2026 winui contributors
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestScope(t *testing.T) {
	for _, args := range [][]string{
		{}, {"powershell", "-a", "app"}, {"inspect"}, {"list-windows", "--all"},
		{"screenshot", "-a", "app", "--capture-screen"}, {"screenshot", "-a", "app", "-o", "guest.png"},
		{"inspect", "-a", "a", "--output=guest.txt"}, {"inspect", "-a", "a", "--on", "sandbox"},
		{"inspect", "--app=", "Foo"}, {"get-value", "a", "-w"}, {"get-value", "a", "-w", "  "},
		{"inspect", "-a", "-w", "1"}, {"inspect", "-a", "app", "-w", "1"}, {"inspect", "-a", "app\x00"},
		{"--doctor", "-a", "1"},
	} {
		if validate(args) == nil {
			t.Errorf("accepted unsafe request %q", args)
		}
	}
	for _, args := range [][]string{{"--doctor"}, {"list-windows", "-a", "test"}, {"inspect", "-w", "0x101"}, {"set-value", "Text", "윈도우 테스트 & 3", "-a", "123"}} {
		got := client(args, func(actual []string) reply {
			if !slices.Equal(actual, args) {
				t.Fatal(actual)
			}
			return reply{Code: 7, Err: []byte("test error")}
		})
		if got.Code != 7 || string(got.Err) != "test error" {
			t.Fatalf("lost child failure: %+v", got)
		}
	}
}

func TestLocalCapture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.png")
	target := []string{"screenshot", "-a", "Demo"}
	args := append(target, "-o", path)
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 4, 6))); err != nil {
		t.Fatal(err)
	}
	for _, result := range []reply{
		{Code: 9, Err: []byte("capture failed")}, {Image: []byte("not PNG")}, {Image: imageBytes.Bytes()[:imageBytes.Len()-10]},
	} {
		got := client(args, func(a []string) reply { return result })
		if got.Code == 0 {
			t.Fatal("accepted failed capture")
		}
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			t.Fatalf("partial output %v", e)
		}
	}
	got := client(args, func(a []string) reply {
		if !slices.Equal(a, target) {
			t.Fatalf("local path sent: %q", a)
		}
		return reply{Image: imageBytes.Bytes()}
	})
	if got.Code != 0 || !strings.Contains(string(got.Out), "4x6") {
		t.Fatal(got)
	}
	got = client(args, func(a []string) reply { t.Fatal("collision ran capture"); return reply{} })
	if got.Code == 0 {
		t.Fatal("overwrote file")
	}
	data, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(data, imageBytes.Bytes()) {
		t.Fatal("damaged output")
	}
	if info, e := os.Stat(path); e != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		t.Fatal("output exposed")
	}
}

func TestTransportLimit(t *testing.T) {
	var req []string
	for _, bad := range []string{"", "[] true", "[]      ", "[1]"} {
		if readJSON(strings.NewReader(bad), 5, &req) == nil {
			t.Fatal(bad)
		}
	}
	if readJSON(strings.NewReader(`["x"]`), 5, &req) != nil || len(req) != 1 || req[0] != "x" {
		t.Fatal(req)
	}
}
