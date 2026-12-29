#!/bin/sh
# Copyright (C) 2026 winui contributors
# SPDX-License-Identifier: GPL-3.0-or-later
set -eu
cd "$(dirname "$0")/.."
case "$(go env GOOS)" in
    darwin|linux) ;;
    *) echo 'Build the client on macOS or Linux.' >&2; exit 1 ;;
esac
mkdir -p dist
export CGO_ENABLED=0
go build -mod=readonly -trimpath -buildvcs=false -o dist/winui .
GOOS=windows GOARCH=amd64 go build -mod=readonly -trimpath -buildvcs=false \
    -ldflags=-H=windowsgui -o dist/winui.exe .
