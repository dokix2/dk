# 환경에서 프로그램 직접 선언하기

[English](environment-plugins.md) · [문서 목록](README.ko.md)

한 팀에서 쓰는 명령은 그 팀의 Git 환경에 함께 넣을 수 있다.
아래 예제에서는 `dk plan hello`로 `dk.toml`과 같은 커밋에 있는 셸 스크립트의 설치 계획을 보고
임시 홈에서 `dk setup hello --yes`로 설치한다.

검색이나 선택 기능이 필요하거나 여러 환경에 배포하려면 [마켓](publishing.ko.md)을 쓴다.

## 직접 선언해 보기

Git, Go와 [지원하는 mise 버전](core.ko.md#버전-정책)을 PATH에 준비한다.
스크립트와 매니페스트를 읽고 dk 소스 디렉터리에서 아래 블록을 실행한다.
예제는 임시 홈에서 `--yes`를 쓰고 로컬 Git 저장소를 만든 뒤 종료할 때 삭제한다.

```sh
(
  set -eu
  umask 077
  scratch="$(mktemp -d)"
  trap 'rm -rf -- "$scratch"' EXIT
  command -v mise >/dev/null
  go build -mod=readonly -trimpath -buildvcs=false -o "$scratch/dk" ./cmd/dk
  dk="$scratch/dk"
  platform="$(go env GOOS)-$(go env GOARCH)"
  export HOME="$scratch/home" TMPDIR="$scratch"
  export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
  unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY
  mkdir "$HOME"
  repo="$HOME/env"
  "$dk" env init --dir "$repo" --machine demo
  cd "$repo"
  mkdir -p features/hello
  program=features/hello/program
  cat > "$program" <<'PROGRAM'
#!/bin/sh
printf 'Hello, %s!\n' "$1"
PROGRAM
  if command -v sha256sum >/dev/null; then
    digest="$(sha256sum "$program" | cut -d' ' -f1)"
  else
    digest="$(shasum -a 256 "$program" | cut -d' ' -f1)"
  fi
  cat >> dk.toml <<'TOML'

[features.hello]
mode = "manage"
version = "1.0.0"
TOML
  cat > features/hello/manifest.json <<JSON
{
  "id": "hello",
  "version": "1.0.0",
  "protocol": 1,
  "platforms": {
    "$platform": {"source": "program", "sha256": "$digest"}
  }
}
JSON
  git add -- dk.toml mise.toml .gitignore features/hello
  git -c user.name=Example -c user.email=test@example.invalid \
      -c core.hooksPath=/dev/null -c commit.gpgsign=false commit -qm example
  "$dk" env bind --dir "$repo" --machine demo
  "$dk" plan hello
  "$dk" setup hello --yes
  "$dk" hello World
  "$dk" plan hello
  "$dk" feature remove hello --yes
)
```

출력에 `Hello, World!`가 포함된다. 두 번째 계획에서 이미 설치한 명령은 `noop`으로 표시된다.
이 예제는 실행 파일을 상대 경로로 지정한다.

## 설치 규칙

`dk.toml`의 `[features.ID]`에서 `mode`를 정한다.

| 모드 | 동작 | 다른 필드 |
| --- | --- | --- |
| `manage` | 선언한 릴리스를 설치한다. | 정확한 `version`을 지정한다. `manifest`의 기본값은 `features/ID/manifest.json`이다. 직접 지정할 때는 JSON 파일의 상대 경로를 쓴다. |
| `observe` | 현재 설치 상태를 확인한다. | `version`과 `manifest`를 생략한다. |
| `ignore` | 이번 계획에서 명령을 제외한다. | `version`과 `manifest`를 생략한다. |

- [마켓 작성법](publishing.ko.md)에 따라 지원 플랫폼 키와 실행 파일 해시를 정한다. 상대 경로는 매니페스트가 있는 디렉터리를 기준으로 해석한다. HTTPS와 GitHub 릴리스 파일도 사용할 수 있다.
- `description`과 `keywords` 같은 검색용 정보는 생략한다. 다른 플러그인에 의존한다면 `schema: 2`와 `requires_plugins`를 추가한다. 직접 선언한 프로그램은 자체 마켓이 없으므로 `from`에는 `marketplace`를 쓴다.
- [구조화된 작업](plugin-commands.ko.md)은 스키마 4를 사용하고 `capabilities.commands`와 `requires_plugins`를 선언한다. 관리 기능을 제공할 때만 `capabilities.management.version`을 넣는다.
- 배포 파일과 매니페스트의 해시, 버전을 함께 갱신한다. 로컬 실행 파일을 변경하려면 `dk feature rollback ID` 또는 `dk feature remove ID`로 미리 본다. 프로그램 데이터와 예약, 환경 선언은 따로 확인한다. 다음에 환경을 적용하면 설정한 버전으로 복원될 수 있다.
