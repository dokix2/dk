# dk

[English](README.md) · [문서 목록](docs/README.ko.md) ·
[릴리스](https://github.com/dokix2/dk/releases)

macOS와 Linux에서 쓸 개발 환경을 Git으로 관리한다. 노트북과 빌드 머신에
같은 버전의 Node.js를 쓰면서 브라우저는 노트북에만 설치할 수 있다.
설치 전에 컴퓨터마다 무엇이 바뀌는지 확인할 수 있다.

## AI로 시작하기

설정하려는 컴퓨터에서 Claude Code나 Codex처럼 터미널 명령을 실행할 수 있는
AI 도구를 열고 아래 내용을 붙여 넣는다.

```text
아래 가이드를 읽고 이 컴퓨터에 dk가 없으면 설치해 줘.
https://raw.githubusercontent.com/dokix2/dk/main/docs/agent-setup.ko.md
기존 환경이 있으면 그걸 쓰고, 없으면 지금 쓰는 도구로 설정 초안을 만들어 줘.
무엇이 바뀌는지 먼저 보여 주고 내가 확인하면 적용해 줘.
```

[설정 가이드](docs/agent-setup.ko.md)에 따라 AI가 이 컴퓨터를 살펴보고
설정 초안을 작성한다. 어떤 도구를 관리할지는 직접 고른다.
AI가 명령을 실행할 때는 앞서 승인한 내용과 지금의 계획이 같은지 대조한다.

환경을 연결한 다음에는 이렇게 요청해 볼 수 있다.

- “터미널에서 실행한 Node.js 버전이 dk에서 본 것과 왜 달라?”
- “선택 앱 목록에 브라우저를 추가해 줘. 설치는 나중에 할게.”
- “새 노트북을 데스크톱과 맞추려면 뭐가 바뀌는지 보여 줘.”

다음 대화에서도 AI가 dk를 찾아 쓰게 하려면
[dk 스킬 예제](https://github.com/dokix2/dk-plugins/blob/main/examples/dk-skill/README.ko.md)를 참고한다.
스킬 없이도 터미널에서 모든 명령을 쓸 수 있다.

## 설치

터미널에서 직접 설치하려면 아래 명령을 실행한다. macOS와 Linux에서 ARM64와
x86-64를 지원한다. `curl`과 `shasum` 또는 `sha256sum`이 필요하다.
[스크립트를 먼저 읽거나 버전을 지정](docs/installation.ko.md)할 수도 있다.

```sh
curl -qfsSL --proto '=https' https://github.com/dokix2/dk/releases/latest/download/install.sh | sh
```

설치 스크립트는 내려받은 파일을 검증하고 `~/.local/bin/dk`에 설치한다.
셸 설정 파일은 그대로 둔다. 셸에서 dk를 찾지 못하면 이 터미널에서
`export PATH="$HOME/.local/bin:$PATH"`를 실행한다.

```sh
dk version
dk inspect bootstrap
```

설치한 버전과 dk가 찾은 도구의 경로를 확인한다. 공개판 설치에는 Go나 GitHub 계정이 필요 없다.

## 한 컴퓨터에서 시작하기

새 디렉터리에 아래 내용을 `laptop.toml`로 저장한다.

```toml
schema = 1

[mise.tools]
node = "22"
```

```sh
dk setup --from ./laptop.toml
```

이 예제에서는 바뀔 내용만 보여 준다. 기본 도구 준비가 필요하면 Git과 셸 설정이
먼저 나올 수 있다. [계획을 읽고 적용하는 방법](docs/environment.ko.md#파일-하나로-시작하기)을
따라 Node.js를 설치하고 버전을 확인한다.

## 평소에 dk를 쓰는 방법

| 하려는 일 | 시작하는 곳 |
| --- | --- |
| 다른 컴퓨터에서도 같은 도구 쓰기 | [환경 예제](examples/dk-env/README.ko.md)를 복사해 [공유 저장소를 연결한다](docs/environment.ko.md#원격-저장소-연결하기). Git에 푸시해도 각 컴퓨터는 마지막으로 적용한 커밋을 유지한다. |
| 연결한 환경에서 필요한 도구 고르기 | 터미널에서 `dk setup --select`를 실행하고 [항목을 고른 뒤](docs/environment.ko.md#터미널에서-항목-고르기) 계획을 확인한다. |
| Claude Code와 Codex에서 같은 스킬 쓰기 | [`agent` 플러그인을 설치](docs/agent.ko.md)하고 스킬을 쓸 클라이언트를 고른다. |
| 업데이트가 막힌 원인 찾기 | [설치 경로와 활성 예약](docs/self-update.ko.md)을 확인한다. |
| 플러그인이나 클라이언트 만들기 | [마켓을 작성](docs/publishing.ko.md)하거나 [JSON-RPC로 dk를 호출](docs/connect.ko.md)한다. |

[변경을 승인하는 방법](docs/concepts.ko.md) · [가이드와 예제 전체 보기](docs/README.ko.md)

## 소스에서 예제 실행하기

Git과 Go 1.26 이상이 필요하다. 처음 빌드할 때 Go 모듈을 내려받을 수 있다.
예제에서는 임시 홈, 로컬 저장소와 셸 플러그인을 쓴다.

```sh
git clone https://github.com/dokix2/dk.git
cd dk
go build -trimpath -buildvcs=false -o ./dk ./cmd/dk
./scripts/check-examples.sh "$PWD/dk"
```

스크립트가 카탈로그 두 개를 다시 만들고 `hello`를 설치한 뒤 업데이트, 이전 버전 복원,
제거까지 진행한다. 기본 환경과 `minimal` 환경도 비교한다.
[로컬 마켓 실습](docs/marketplaces.ko.md#로컬에서-따라-하기)에서 각 단계를 직접 실행해 볼 수 있다.

## 기여와 배포

`main`을 대상으로 PR을 열거나 다시 열 때, 또는 PR에 커밋을 추가할 때
[CI](.github/workflows/ci.yml)가 Linux와 macOS에서 테스트한다.
병합 후 테스트를 반복하지 않는다. 새 안정판 태그를 푸시하면 [릴리스 절차](docs/development.ko.md#dk-안정판-배포하기)가 시작된다.

[기여 방법](CONTRIBUTING.ko.md) · [내부 구조](docs/architecture.ko.md) ·
[보안 안내](SECURITY.ko.md) · [MIT 라이선스](LICENSE) · [외부 의존성 고지](THIRD_PARTY_NOTICES)
