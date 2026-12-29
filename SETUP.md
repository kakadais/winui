# Set up a Windows test desktop

Use a Windows x64 test machine and a standard account you control. You need
permission to run Task Scheduler jobs as that account, a working OpenSSH server,
and an interactive user signed into the physical or VM console. This setup
does not require automatic login, changes to application security settings
or additional listening ports. It does not operate the login or UAC screens.

## 1. Prepare the client

Install Go 1.26+ and OpenSSH at `/usr/bin/ssh` on macOS or Linux. From the
repository root run `./scripts/build.sh`. The two output files are
`dist/winui` for this computer and `dist/winui.exe` for Windows x64.

Choose a dedicated SSH alias in your private `~/.ssh/config`. For example,
replace the reserved example domain and user below with your own settings.

```sshconfig
Host windows-test
    HostName windows.example.invalid
    User test-user
    ForwardAgent no
    StrictHostKeyChecking yes
```

Verify the server's host key through an independent trusted channel before
enrolling it. Configure key authentication for the same account you sign in
with on the console. Confirm `ssh -T -o BatchMode=yes windows-test whoami`
works. Keep any jump host, key paths and other connection details local.

The SSH shell must start in the Windows user profile and support executable
paths relative to it with forward slashes. Use the default local AppData
location. The command launched through SSH is always
`AppData/Local/Programs/WinUIBridge/winui.exe request`.

## 2. Prepare the Windows account

1. Get the x64 archive from the official [WinApp CLI releases](https://github.com/microsoft/winappCli/releases).
   This setup was tested with [v0.9.0](https://github.com/microsoft/winappCli/releases/tag/v0.9.0).
   Verify the download and publisher. Extract the distribution, including its
   companion files, so the executable is at
   `%LOCALAPPDATA%\Programs\WinAppCLI\winapp.exe`.
2. In the same user's PowerShell console, make a new folder. Stop if it already
   exists. Check for an existing deployment before replacing anything.

```powershell
New-Item -ItemType Directory -Path "$env:LOCALAPPDATA\Programs\WinUIBridge" -ErrorAction Stop
& "$env:LOCALAPPDATA\Programs\WinAppCLI\winapp.exe" --version
```

3. Copy the worker from the client. Compare the local SHA-256 digest with
   `Get-FileHash "$env:LOCALAPPDATA\Programs\WinUIBridge\winui.exe"` on Windows.

```sh
shasum -a 256 dist/winui.exe
scp dist/winui.exe windows-test:AppData/Local/Programs/WinUIBridge/
```

## 3. Register one on-demand task

Review and run this block in Windows PowerShell as the same user. It registers
one **interactive, limited** task with no trigger or stored password. The
worker only runs when requested. Keep the task and executables writable only
by trusted accounts.

```powershell
$ErrorActionPreference = 'Stop'
$taskName = 'WinUIBridge'
$folder = Join-Path $env:LOCALAPPDATA 'Programs\WinUIBridge'
$exe = Join-Path $folder 'winui.exe'
$cli = Join-Path $env:LOCALAPPDATA 'Programs\WinAppCLI\winapp.exe'
if (!(Test-Path -LiteralPath $exe -PathType Leaf) -or !(Test-Path -LiteralPath $cli -PathType Leaf)) {
    throw 'Check the bridge and WinApp CLI locations.'
}
if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) {
    throw 'A task with this name already exists. Inspect it before continuing.'
}
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$action = New-ScheduledTaskAction -Execute $exe -Argument 'desktop' -WorkingDirectory $folder
$settings = New-ScheduledTaskSettingsSet -MultipleInstances Queue -ExecutionTimeLimit (New-TimeSpan -Minutes 2) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName $taskName -Principal $principal -Action $action -Settings $settings -Description 'Run a single winui request in the signed-in console on demand.'
```

## 4. Verify

On the client run the following commands. The diagnostic should report the
WinApp CLI version and active console session. It does not read window contents.

```sh
export WINUI_HOST=windows-test
./dist/winui --doctor
./dist/winui --disconnect
```

Use a disposable application with a known text field and button to try the
[examples](README.md#inspect-and-act). Verify the test window's process and
handle before interacting. Test a missing selector before a harmless action
and check that the later action is skipped.

## Troubleshooting

| Symptom | Check |
|---|---|
| Unknown host key, login or routing error | Test the alias with OpenSSH. Resolve the verification failure before continuing. |
| Control socket or directory error | Check that `~/.ssh/winui-mux` is a real directory owned by the client user with permissions `0700`. For long socket paths try `--fresh`. |
| Missing worker or command not found | Check the SSH account, initial working directory and both executable paths. |
| Desktop worker did not start | Check `Get-ScheduledTaskInfo WinUIBridge` and the signed-in console user. A disconnected RDP session is not a test console. |
| Wrong window or stale PID | Run `list-windows` again and recheck the selected window. |
| Interrupted request | Wait for any outstanding work, then inspect the target. Do not resubmit an uncertain mutation. |

The SSH request process creates a local named pipe restricted to its user.
The task connects from a non-elevated active console. Each request closes its
pipe when done. The client uses [OpenSSH connection sharing](https://man.openbsd.org/ssh_config#ControlPersist)
for 15 idle seconds. This does not create a new network service.

## Remove or upgrade

Close the idle connection with `./dist/winui --disconnect` and wait for
any in-flight request. Inspect the task on Windows first.

```powershell
$task = Get-ScheduledTask -TaskName WinUIBridge -ErrorAction Stop
$task.Actions | Format-List Execute, Arguments, WorkingDirectory
```

After confirming ownership and that the task is idle, run
`Unregister-ScheduledTask -TaskName WinUIBridge` and remove only the installed
`winui.exe`. Remove its directory only if empty. Remove the client binary
separately. Keep shared OpenSSH and WinApp CLI installations intact.
For upgrades, back up the previous pair, update the idle Windows worker
first and the client second, and verify both before discarding backups.
