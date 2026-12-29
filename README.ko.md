# winui

macOS 또는 Linux 터미널에서 SSH를 통해 Windows의 애플리케이션을 테스트하는 도구입니다. Windows SSH 세션과 로그인한 데스크톱을 연결해 [Microsoft WinApp CLI](https://github.com/microsoft/winappCli)의 UI 자동화 명령을 실행합니다. Microsoft의 WinUI 프레임워크와 별개인 독립 프로젝트입니다.

[English](README.md) · [Windows 설치와 제거](SETUP.md) · [GPL-3.0-or-later](LICENSE)

## 시작하기

1. 클라이언트에 Go 1.26 이상과 OpenSSH를 준비하고 저장소 루트에서 `./scripts/build.sh`를 실행합니다.
2. [설치 안내](SETUP.md)에 따라 Windows x64 시험기에 WinApp CLI와 `dist/winui.exe`를 설치하고, 화면에 로그인한 사용자 계정으로 요청 시에만 실행되는 `WinUIBridge` 작업을 등록합니다.
3. 개인 SSH 설정에 시험기 접속 정보와 별칭을 지정합니다. 서버의 호스트 키를 별도로 확인한 뒤 키 인증을 설정합니다. 프로그램에는 기본 접속 대상이 없습니다. `--host`가 `WINUI_HOST`보다 우선합니다.

```sh
export WINUI_HOST=windows-test
./dist/winui --doctor
./dist/winui list-windows -a "$APP_PID" --json
./dist/winui inspect -w "$HWND" --json
```

`APP_PID`는 시험 대상 프로세스 ID입니다. 창 목록에서 해당 프로세스의 `hwnd`를 확인해 `HWND`로 지정합니다. 비밀번호·개인정보가 없는 시험 창만 사용하세요.

## 한 창에서 여러 단계 실행

예시의 `Name`과 `Apply`를 실제 창의 요소 이름으로 바꿉니다.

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

- `inspect`, `get-property`, `get-value`, `set-value`, `invoke`를 순서대로 실행합니다. 각 단계 직전에 창 소유 PID와 콘솔 세션을 확인합니다. 입력 전체 최대 16단계, 전송 형식 기준 64 KiB, 단계 출력 합계 4 MiB, 전체 UI 실행 45초입니다.
- 조회 성공은 기대값과 일치한다는 뜻이 아닙니다. 읽은 값으로 다음 행동을 결정할 때는 요청을 나눕니다. 종료 코드와 결과 JSON의 `steps`를 함께 확인합니다. 첫 실패에서 멈추며 이전 단계의 변경은 남습니다.
- 단일 명령은 `-a` 또는 `-w`로 대상을 지정합니다. `./dist/winui screenshot -w "$HWND" -o result.png`는 해당 창만 새 PNG에 저장합니다. 출력과 화면 캡처에 민감한 정보가 포함될 수 있습니다.

## 연결과 복구

- 한 번에 하나의 요청만 실행합니다. 전용 SSH 연결은 유휴 15초 후 종료합니다. `./dist/winui --disconnect`로 즉시 닫거나 `./dist/winui --fresh --doctor`로 새 연결에서 진단할 수 있습니다.
- 통신이 끊기거나 시간 제한을 넘겨도 Windows에서 동작을 완료했을 수 있습니다. 자동 재전송은 하지 않습니다. 대상 상태를 확인할 수 없다면 변경 명령을 반복하지 마세요.
- 이 Windows 계정으로 SSH에 접속할 수 있는 사람은 해당 데스크톱을 조작할 수 있습니다. 접근 권한을 제한한 전용 시험 계정을 권장합니다. 관리자 동의·로그인 화면을 자동화하지 마세요.
- 자세한 명령은 `./dist/winui --help`와 [사용 예시](README.md#inspect-and-act)를 참고하세요.

## 라이선스

이 프로젝트의 코드와 문서는 [GNU 일반 공중 사용 허가서 제3판](LICENSE) 또는 그 이후 판에 따라 공개합니다. 별도로 설치하는 프로그램과 라이브러리의 라이선스는 [외부 구성 요소 안내](THIRD_PARTY_NOTICES.md)를 참고하세요.
