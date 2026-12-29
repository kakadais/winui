# winui

**Run Windows UI Automation from a macOS or Linux terminal over SSH.**

[한국어 안내](README.ko.md) · [Windows setup](SETUP.md) · [GPL-3.0-or-later](LICENSE)

A command started through Windows OpenSSH runs outside the interactive desktop.
`winui` hands one request to a short-lived worker in your signed-in console.
Use it for testing a desktop application on a Windows machine or VM you control.
The worker runs [Microsoft WinApp CLI](https://github.com/microsoft/winappCli)
as the same user. This is an independent project, unrelated to the WinUI framework.

```text
macOS / Linux          Windows SSH session       Signed-in Windows console
winui  ─── SSH ─────▶  winui.exe request  ────▶  winui.exe desktop → winapp ui
                      user-only local pipe       on-demand task
```

## Build and connect

Use Go 1.26 or later and OpenSSH. Build both programs from a checkout.

```sh
./scripts/build.sh
./dist/winui --help
```

Follow [SETUP.md](SETUP.md) to install the Windows worker and register the task.
Supply an alias from **your** OpenSSH configuration. There is no default host.
`--host` takes precedence over `WINUI_HOST`. Keep addresses, usernames, keys,
ports and jump hosts in your private SSH configuration.

```sh
export WINUI_HOST=windows-test
./dist/winui --doctor
./dist/winui --host windows-test list-windows -a "$APP_PID" --json
```

Set `APP_PID` to your test application's process ID. Pick the exact window using
`processId` and `hwnd` in the result. Use a disposable test window with no
sensitive content.

## Inspect and act

```sh
./dist/winui inspect -w "$HWND" --json
./dist/winui get-value "Name" -w "$HWND"
./dist/winui set-value "Name" "demo" -w "$HWND"
./dist/winui invoke "Apply" -w "$HWND"
./dist/winui screenshot -w "$HWND" -o result.png
```

Replace the selectors with those shown by `inspect`. A single command takes
one target, either `-a <process-or-pid>` or `-w <hwnd>`. Window captures require
a **new** local PNG path. Keep captures and UI output out of source control.

### Batch a known sequence

The example reads, changes, verifies, applies, and reads again in one SSH
request. Both numeric PID and HWND (decimal or `0x`) are required.

```sh
./dist/winui batch -a "$APP_PID" -w "$HWND" <<'JSON'
[
  ["get-value", "Name"],
  ["set-value", "Name", "demo"],
  ["get-value", "Name"],
  ["invoke", "Apply"],
  ["get-value", "Name"]
]
JSON
```

One input array per step. Allowed actions are `inspect [selector]`,
`get-property selector [--property name]`, `get-value selector`,
`set-value selector text` and `invoke selector`. The final argument of a step
may be `--json`. No other switches, values starting with `-`, nested batches,
captures or foreground input are accepted in a batch.

- The whole input is validated first. The worker checks the active console and
  window owner before each step. One request at a time, up to 16 steps, 64 KiB
  encoded request, 4 MiB combined step output and 45 seconds of UI execution.
- A successful read does **not** compare the value with an expectation. Split
  the sequence if the next action depends on a result. A batch stops at its first
  error. Earlier actions remain in effect.
- Check the process exit code and the `steps` array, even on failure. The report
  includes the PID, HWND, planned `total` and each attempted step. Output fields
  are strings and may be omitted when empty. A transport or input error can
  produce only stderr.

Example of a one-step report

```json
{"pid":2000,"hwnd":"0x1234","total":1,"steps":[{"step":1,"action":"get-value","code":0,"stdout":"demo\r\n","elapsedMs":160}]}
```

## Connection lifetime and recovery

- A private OpenSSH control socket is reused for up to 15 idle seconds.
  `./dist/winui --fresh --doctor` opens a separate connection for this request.
  `./dist/winui --disconnect` closes an idle connection early.
- **No automatic replay.** If the reply is lost, the worker may still be
  running. Check the application state with a read before deciding what is safe
  to do. Avoid repeating an uncertain click or submission.
- On a busy error, wait for the active request to finish. For a changed window,
  get a fresh PID and HWND. For a host key error, verify the machine and its key
  independently. For console errors, check the interactive session and the
  [scheduled task](SETUP.md#troubleshooting).
- Anyone with access to this Windows user over SSH may be able to interact
  with the user's desktop. Use a dedicated test account and trusted SSH
  configuration. The bridge provides no protection from other programs running
  as that user. Do not use it for passwords, consent prompts or private screens.

## Development

```sh
go test ./...
go test -race ./...
go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
```

The client targets macOS and Linux. The build script targets Windows x64 for the
worker. A real desktop is required for end-to-end tests. Custom-drawn controls
may have no UI Automation elements.

## License

Copyright (C) 2026 winui contributors.
You may redistribute and modify this project's code and documentation under the
[GNU General Public License](LICENSE), version 3 or any later version, without
warranty. SPDX identifier `GPL-3.0-or-later`.
See [third-party notices](THIRD_PARTY_NOTICES.md) for dependency licenses.
