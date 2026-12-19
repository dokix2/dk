# 기본 도구 준비하기

[English](core.md) · [문서 목록](README.ko.md)

설정할 때 `environment_pending`이 나오면 dk가 환경 계획을 세우기 전에 필요한 도구부터
준비하는 중이다. 기본 도구만 따로 확인해도 된다. Mac에서는 Apple이 제공하는 Git과
Homebrew로 설치한 Git이 함께 있는지 살펴본다.

```sh
command -v git
dk inspect bootstrap
dk core status
dk setup --core --json
```

앞의 세 명령이 보여 주는 경로를 비교한다. 마지막 명령은 Git과 mise를 어떻게 준비할지 보여 준다.
macOS에서는 Homebrew도 포함한다. GitHub CLI도 필요하면 `--github`를 붙인다.

패키지 출처, 필요한 권한과 변경할 셸 시작 파일을 확인한다.
승인하려면 같은 설치 명령에 `--yes --plan-id ID`를 붙인다.
설치 중 입력할 내용이 있으면 터미널에서 진행한다. 설치 후 `dk core status`로 다시 확인한다.

AI에게 맡겼다면 어떤 시작 파일이 바뀌고 그다음부터 어느 Git이 실행될지 보여 달라고 한다.
기본 도구가 준비되면 [환경을 다시 미리 본다](environment.ko.md#파일-하나로-시작하기).

## dk 설치와 교체

처음 설치한다면 [릴리스 설치 스크립트](installation.ko.md)를 사용한다.
수동으로 설치하거나 교체하려면 새 실행 파일의 배포자와 해시부터 확인한다.
설치 대상 디렉터리 밖에서 신뢰하는 빌드로 `./dk core install-self`를 실행한다.
대상은 `~/.local/bin/dk`다. 계획에 표시된 `install`, `replace`, `noop` 중 어떤 작업인지 확인한다.

변경을 승인하려면 `--yes --plan-id ID`를 붙여 다시 실행한다. 설치 도구가 대상과 준비한 파일을
다시 검증하고 버전 명령을 실행한 뒤 파일을 교체한다. 대상이 심볼릭 링크이거나 소유자가 다르거나
실행 파일을 식별할 수 없으면 dk는 교체를 거부한다. Go 모듈 경로만으로 제작자의 신원을 확인할 수는 없다.

작업 후 `command -v dk`, `dk version`, `dk core status`를 확인한다.
새 버전을 가져오는 방법은 [dk 업데이트](self-update.ko.md)를 참고한다.
`dk core update git` 같은 도구 업데이트는 별도로 실행한다.

### 제거하기

`dk schedule list --live`로 예약을 확인하고 `~/.local/bin/dk core uninstall-self`를 실행한다.
`schedules`, `links`, `issues`를 검토한다. 관련 작업을 비활성화하고 의존하는 연결을 하나씩 해제한 다음
새 계획을 요청한다. 의도한 `changes` 계획만 `--yes --plan-id ID`로 승인한다.
실행 파일을 제거해도 도구, 플러그인, 인증 정보, 설정과 저장된 실행 시간은 유지된다.
[예약 복구 절차](schedule-lifecycle.ko.md)도 참고한다.

## 경로와 관리 주체 확인하기

셸과 dk가 서로 다른 경로를 보여 준다면 `type -a git`으로 Git을 찾는 순서를 확인한다.
다른 도구의 경우 `git`을 해당 명령으로 바꾼다. 여러 경로가 같은 파일을 가리키면 설치 한 건으로 센다.
링크가 끊어져도 원래 위치에 실행 파일이 남아 있을 수 있다.

| 표시된 내용 | 확인할 사항 |
| --- | --- |
| macOS의 `/usr/bin/git` | dk는 Apple이 제공한 파일을 보존한다. 개발 도구를 찾지 못하면 버전 확인 때문에 설치 창이 뜨지 않도록 시스템 스텁을 실행하지 않는다. |
| `multiple_installations` 또는 `multiple_homebrew_versions` | 경로와 버전을 비교하고 어떤 설치본을 유지할지 먼저 정한다. |
| `different_manager` | 다른 사본을 설치하기 전에 현재 파일을 어느 패키지 관리자가 설치했는지 확인한다. |
| `dk-legacy` | 데이터 디렉터리의 `dk/core/installs/` 아래에 기존 설치본이 있다. dk는 경로를 조사할 때 파일을 옮기지 않는다. 셸이 어느 파일을 쓰는지 확인한다. |

### 셸 시작 파일

- zsh에서는 `.zshenv`와 `.zprofile`을 살펴본다. dk는 `.zshrc`를 그대로 둔다.
- bash에서는 `.bashrc`와 함께 `.bash_profile`, `.bash_login`, `.profile` 중 처음 적용되는 로그인 파일을 살펴본다.
  새 로그인 파일이 필요하면 dk는 `.bash_profile`을 쓴다.

dk는 시작 파일을 실행하지 않고 읽는다. 관리 구역을 직접 편집했거나 심볼릭 링크, 별도 `ZDOTDIR`,
안전하지 않은 파일 권한이 있으면 변경을 보류할 수 있다.
새 터미널에서도 경로가 다르면 별칭, PATH 순서, 활성 Python 가상 환경과 뒤에 실행되는 셸 명령을 확인한다.

Git 작성자 설정과 GitHub 접근 권한은 따로 확인한다.
저장소를 가져올 세션에서 접근을 확인하고 인증 정보는 환경 파일에 넣지 않는다.

## 도구 업데이트 검토하기

```sh
dk core status git
dk core outdated
dk core update git --json
```

상태 조회는 로컬에서 이루어진다. 후보 버전 조회는 패키지 관리자에 접속할 수 있다.
검토한 변경을 적용하려면 `--yes --plan-id ID`를 붙여 다시 실행한다.
도구 이름을 생략하면 여러 도구가 대상이 될 수 있다. 일부만 성공했다면 `dk core status`를 다시 확인한다.
외부 패키지 관리자가 의존성이나 메타데이터를 변경할 수도 있다.

macOS에서는 같은 Homebrew 설치본이 Git, gh와 mise를 관리한다.
Linux의 Git과 gh는 배포판의 APT 또는 DNF 업그레이드 절차를 따른다.
Linux에 독립 설치한 mise는 검증한 릴리스 파일을 사용한다.
도구가 사라졌다면 설치 계획을 다시 확인한다. 설치된 버전이 고정한 버전보다 높다면 다운그레이드 여부를 별도로 판단한다.

## 버전 정책

`dk.toml`에서 정확한 버전, 최소 버전 또는 최신 안정판을 지정할 수 있다.
아래 숫자는 문법 예시이며 실제 제공 버전은 관리 도구에 따라 달라진다.

```toml
schema = 1

[core.versions]
git = "2.54.0"
gh = "latest"
mise = ">=2026.12.9"
brew = ">=7.0.0"
```

Homebrew 자체에는 최소 버전 또는 `latest` 정책을 쓸 수 있다. 지원하는 mise의 최소 버전은 `2026.12.9`다.
요청한 버전을 구할 수 없으면 작업이 보류된다. [설정 적용 순서](environment-format.ko.md#적용-순서)를 참고한다.
공통 정책은 루트에 두고 각 컴퓨터를 연결한 뒤 `dk status --all`로 확인한다.
