# 환경 저장소 시작 예제

[English](README.md) · [환경 작성법](https://github.com/dokix2/dk/blob/main/docs/environment.ko.md)

한 컴퓨터에서 두 환경을 비교하는 예제다. 기본 환경은 Node.js 22를 요청한다.
`--environment minimal`을 선택하면 언어 런타임을 관리하지 않는다.
두 환경 모두 `workstation` 프로필을 적용해 기존 Codex 설치를 그대로 둔다.

`.gitignore`를 포함해 이 폴더 전체를 빈 Git 저장소 루트에 복사한다.
먼저 컴퓨터 이름과 SSH 별칭을 바꾼다.

[AI에게 맡길 때](https://github.com/dokix2/dk/blob/main/docs/agent-setup.ko.md)는
“노트북과 워크스테이션에서 같은 런타임을 쓰고 싶어. 노트북의 기존 CLI는 그대로 두고
바뀔 파일부터 보여 줘”라고 요청한다. 제안한 컴퓨터 이름과 프로필 파일 이름이 맞는지 확인한다.

| 파일 | 수정할 내용 |
| --- | --- |
| [dk.toml](dk.toml) | `minimal` 환경. 필요하면 `[core.versions]`나 `[native]`도 여기에 추가한다. |
| [mise.toml](mise.toml) | 공통 도구와 컴퓨터 목록. 테이블 이름의 `workstation`은 기기 이름으로, `host` 값은 SSH 별칭으로 바꾼다. |
| [profiles/workstation.toml](profiles/workstation.toml) | 기기별 예외. 기기 이름을 바꾸면 파일 이름도 맞춘다. |
| [toolsets/minimal/mise.toml](toolsets/minimal/mise.toml) | 언어 런타임을 관리하지 않는 대체 구성 |
| [optional.toml](optional.toml) | 선택해서 설치할 수 있는 Homebrew 예제 두 개. Linux에서는 교체하거나 생략한다. |

개발 도구를 설치하지 않고 두 계획을 비교하려면 dk를 빌드한 소스 디렉터리에서
`./scripts/check-examples.sh "$PWD/dk"`를 실행한다. 이 스크립트는 임시 홈을 사용한다.

버전 고정과 저장소 연결, 변경 적용은 [환경 작성법](https://github.com/dokix2/dk/blob/main/docs/environment.ko.md)을 따른다.
인증 정보는 Git에 넣지 않는다. 공개 예제에서는 실제 기기 정보를 뺀다.
