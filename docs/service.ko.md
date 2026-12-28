# 로그인한 사용자의 상시 서비스 관리

[English](service.md) · [문서 목록](README.ko.md) · [JSON-RPC](connect.ko.md)

`dk service`는 이 컴퓨터에서 사용자 권한으로 실행할 프로그램을 등록한다.
로그인 시 시작과 현재 실행을 따로 제어한다. 서버나 봇은 터미널 입력 없이
전경에서 계속 실행되어야 한다. 언어나 dk 플러그인 여부에는 제한이 없다.
정해진 시간에 끝나는 작업을 반복하려면 [예약](schedule.ko.md)을 사용한다.

## 등록과 검토

예를 들어 게시판 서버를 등록할 때는 아래처럼 실행한다. 경로는 이 컴퓨터의
실제 실행 파일과 작업 디렉터리로 바꾼다.

```sh
dk service add board --cwd "$HOME/projects/board" --restart always --json -- \
  /opt/example/bin/python3 -B server.py --port 18787 --proxy 18443
```

- 이름은 영문 소문자로 시작하고 소문자·숫자·하이픈으로 최대 63자까지 쓴다.
- `--cwd`와 실행 파일은 절대 경로로 지정한다. `--` 뒤는 실행 파일부터
  순서대로 보존하는 인자 배열이다. dk가 셸을 거치거나 PATH에서 명령을 찾지 않는다.
  빈 인자를 포함해 최대 256개, 전체 32 KiB이며 제어 문자는 받지 않는다.
- `--restart on-failure`가 기본값이다. 비정상 종료 뒤 OS가 다시 실행한다.
  `always`는 정상 종료 뒤에도 다시 실행한다. 두 설정 모두 명시적으로 중지할 수 있다.
- 로그인 셸 환경을 복사하지 않는다. 명령과 인자는 등록부, OS 파일, 상세 조회와
  검토 결과에 남는다. 비밀값은 프로그램의 별도 보안 저장소에서 읽도록 한다.

변경 명령은 먼저 계획을 보여 준다. 대상 컴퓨터, 명령, 인자, 디렉터리와 정책을
검토한다. `state=changes`면 **같은 명령**에 `--yes --plan-id ID`를 추가한다.
`add`의 dk 옵션은 모두 `--` 앞에 둔다. `ID`는 방금 검토한 `plan_id`로 바꾼다.

```sh
dk service add board --cwd "$HOME/projects/board" --restart always --json \
  --yes --plan-id ID -- /opt/example/bin/python3 -B server.py --port 18787 --proxy 18443
```

`add`는 실행하지 않고 자동 시작도 끈 상태로 저장한다. 같은 이름과 설정으로
다시 등록하면 `state=ok`와 `action=noop`을 반환한다. 다른 이름에 같은 명령과
작업 디렉터리를 중복 등록할 수 없다. `state=blocked`면 CLI 종료 코드는 2다.
다시 시도하기 전에 `reason`을 확인한다. 컴퓨터나 등록부, 실행 대상 또는 관찰한
상태가 계획과 달라지면 새로 검토한다.

## 자동 시작과 수동 중지

각 행은 별도로 승인한다. 지금 실행하고 다음 로그인 때도 실행하려면
`enable`과 `start`를 각각 검토한다.

| 명령 | 이번 세션 | 다음 로그인 |
| --- | --- | --- |
| `dk service enable board` | 그대로 유지 | 시작 |
| `dk service disable board` | 그대로 유지 | 시작하지 않음 |
| `dk service start board` | 시작하고 종료 시 복구 정책 적용 | 설정 유지 |
| `dk service stop board` | 실행과 대기 중인 재시작 모두 중지 | 설정 유지 |
| `dk service restart board` | 다시 시작. 중지 상태라면 시작 | 설정 유지 |
| `dk service remove board` | 먼저 중지한 뒤 등록 해제 | 시작하지 않음 |

`stop` 뒤에는 직접 시작하거나 자동 시작을 켜 둔 다음 로그인까지 멈춘다.
다음 로그인 이후에도 멈춰 두려면 `disable`도 승인한다.

## 상태와 로그

```sh
dk service list --json
dk service status board
dk service logs board --lines 50
```

`list`와 `status`는 기본적으로 사용자 서비스 관리자에 현재 상태를 조회한다.
명령과 인자는 `status`에서만 표시한다.
`enabled`는 로그인 등록, `loaded`는 사용자 서비스 관리자가 읽어 둔 상태,
`running`은 현재 실행 여부다. `pid`, `last_exit`, `reason`은 확인할 수 있을 때 표시한다.
`state=unknown`이면 로그인 세션과 등록 파일을 확인한다. 응답 유실이나
등록 중단 뒤에는 현재 상태와 로그부터 확인하고 필요한 명령만 다시 검토한다.
`removing`이 남았다면 `remove` 계획으로 정리를 마친다. 수정된 파일이나
다른 프로그램의 등록은 그대로 둔다.

로그는 각 출처에서 기본 50줄, 1~1,000줄 범위로 최대 128 KiB까지 표시한다.
로그에 민감한 내용이 있을 수 있다. 프로그램의 데이터와 로그는 제거할 때도 남는다.

## 기존 LaunchAgent 하나 가져오기

```sh
dk service discover
dk service import org.example.reader --name reader --json
```

`discover`는 이 사용자의 `~/Library/LaunchAgents`에서 후보를 조회한다.
실행하지 않으며 인자와 환경변수 값도 출력하지 않는다. `available`인 항목 하나를
레이블로 선택한다. 원본의 명령과 환경, 로그 경로, 계획의 `original_sha256`과
실행 상태를 확인한 뒤 그 계획만 승인한다. 원본 파일, 레이블과 실행 중인 PID를
그대로 인계한다. 중지된 항목도 자동으로 실행하지 않는다.

파일명과 `Label`이 일치하고 상시 실행 정책이 있는 사용자 소유 XML plist를 지원한다.
`KeepAlive`는 참이거나 `SuccessfulExit=false`인 사전이어야 한다.
`WorkingDirectory`를 생략하면 `/`로 간주한다. 로그 경로가 있으면
`~/Library/Logs` 아래여야 한다. 바이너리 plist, 시간 기반 트리거, 알 수 없는 조건,
링크나 안전하지 않은 파일은 가져오지 않는다. 원본이 달라졌거나 실행 중인
명령이 다르면 중지·삭제하지 않는다. 가져온 항목을 제거하면 원본은 제거 계획의
`before.private_file` 경로에 보관된다. 자동 시작 폴더 밖에 있으므로 다음 로그인 때 실행되지 않는다.

## 기기별 저장과 실행

등록부는 `$XDG_DATA_HOME/dk/services/registry.json`에 권한 0600으로 저장한다.
기본 데이터 경로는 `~/.local/share`다. dk 데몬은 없다.

- macOS는 [사용자 launchd](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html)를 쓴다.
  자동 시작을 켜면 `~/Library/LaunchAgents`, 끄면 `~/Library/Application Support/dk/services`에 plist를 둔다.
  수동 중지는 현재 GUI 세션에서 해당 레이블을 `bootout`한다. 새 서비스는
  `~/Library/Logs/dk/NAME.log`에 표준 출력과 오류를 함께 기록한다.
- Linux는 [systemd 사용자 서비스](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html)를 쓴다.
  `$XDG_CONFIG_HOME/systemd/user`의 유닛과 `default.target.wants` 링크를 따로 관리하고
  사용자 저널을 읽는다. 로그인 시점은 사용자 관리자가 시작할 때다.
  이미 사용 중인 linger 설정과 시스템 서비스는 바꾸지 않는다.

승인은 지정한 경로에서 프로그램을 실행할 권한이다. 이후 프로그램 업데이트나
스크립트 내용까지 고정하지 않는다. 같은 계정에서 별도로 띄운 프로세스나 다른 기기의
중복 실행은 프로그램 소유자가 확인한다.
