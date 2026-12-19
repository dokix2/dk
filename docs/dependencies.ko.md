# 플러그인 의존성

[English](dependencies.md) · [문서 목록](README.ko.md)

어떤 플러그인이 왜 남아 있는지 궁금하면 `dk plugin why ID`를 실행한다.
그 플러그인에 의존하는 프로그램과 다른 클라이언트의 스킬까지 확인할 수 있다.
제거를 제안하기 전에 어디서 쓰는지 알려 준다. dk는 항목 하나만 바꿀 때도
나머지 항목이 계속 작동할지 확인한다.

## 프로그램부터 확인하기

[message](../examples/dependencies/message/plugin.json)는 `greet`가 필요하다.
`mark`는 선택할 수 있다. 임시 홈에 [예제 마켓을 `deps`로 등록](marketplaces.ko.md#의존성-선택하기)한 뒤
설치 계획을 확인한다.

```sh
dk plugin install deps/message
```

계획을 확인한 뒤 같은 명령에 `--yes --plan-id ID`를 붙이고 방금 받은 ID로 승인한다.
`dk plugin why greet --json`에 `message`가 사용처로 나오는지 살펴본다.

이제 `dk plugin install deps/message --optional mark`로 미리 보고 새 ID로 승인한다.
[선택에 따른 인사말 차이](../examples/dependencies/README.ko.md)를 살펴보고
`dk plugin why mark`로 사용처를 확인한다. `why`는 로컬 기록을 읽는다.
마켓에 접속하거나 플러그인을 실행하지 않는다.

`mark`를 더 이상 쓰지 않으려면 `dk plugin install deps/message --no-optional`로 미리 본다.
이 선택은 현재 컴퓨터의 `message`에만 적용된다. 사용처가 없어져도 `mark` 자체는 설치된 채로 남을 수 있다.

## 관리 항목 추가하기

가령 `brief` 스킬의 `1.4.0` 버전부터 인수인계 내용을 위키에 저장한다고 하자.
[스킬 매니페스트](dependencies/skill.json)는 예시 플러그인 `wiki`의 버전 `1.3.0` 이상 `2.0.0` 미만을 요구한다.
`calendar`는 선택 사항이다. 스킬을 두 클라이언트에 연결하면 두 대상이 호환되는 제공자 하나를 함께 쓴다.

```text
skill.brief.claude  ─┐
                     ├── wiki >=1.3.0 and <2.0.0
skill.brief.codex   ─┘
```

한 대상에서 제거해도 다른 대상의 요구 조건은 유지된다.
관련 없는 환경 설정을 수정했다고 두 연결을 제거할 권한이 생기지는 않는다.
이전 버전으로 복원할 때도 그 릴리스의 요구 조건과 현재 사용처를 모두 점검한다.
설치한 프로그램이 여전히 사용 중이면 `dk plugin why ID`로 확인하고 호출자별로 변경을 검토한다.

공통 도구 정책과 [고정 버전](marketplaces.ko.md#다른-컴퓨터와-버전-고정-공유하기)은 환경 저장소에 둔다.
항목별 매니페스트는 콘텐츠 저장소에 둔다. 선택 기능과 대상은 각 컴퓨터에서 지정한다.
환경의 일부만 적용해도 선택하지 않은 사용처의 제약은 유지된다.

[의존성 해결 규칙](dependencies/contract.ko.md) · [검증 사례](dependencies/cases.ko.md) ·
[관리자 구현](resource-managers.ko.md) · [CLI와 RPC 테스트](../internal/cli/plugin_dependencies_test.go)
