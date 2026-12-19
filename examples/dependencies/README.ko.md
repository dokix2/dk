# 필수 플러그인과 선택 플러그인 예제

[English](README.md) · [문서 목록](../../docs/README.ko.md)

한쪽에서는 `Hello, Ada!`가, 다른 쪽에서는 `[Hello, Ada!]`가 나오는 이유는 뭘까?
[message](message/dk-message)는 항상 [greet](greet/dk-greet)에서 인사말을 받아 온다.
`message`에 [mark](mark/dk-mark)를 선택한 경우에만 대괄호가 붙는다.

[의존성 선언](message/plugin.json)과 스크립트에서 `DK_ENABLED_OPTIONAL`을 확인하는 부분을 비교한다.
다른 플러그인을 위해 `mark`를 설치해도 이 인사말은 바뀌지 않는다.

| 선택 | `dk message Ada` 실행 결과 |
| --- | --- |
| 옵션 없이 처음 설치 | `Hello, Ada!` |
| `--optional mark` | `[Hello, Ada!]` |
| `--no-optional` | `Hello, Ada!` |

[의존성 선택 예제](../../docs/marketplaces.ko.md#의존성-선택하기)를 따라 하거나
[로컬 검증 스크립트](../../scripts/check-examples.sh)로 임시 홈에서 세 가지 경우를 모두 실행한다.
이 디렉터리에서는 상대 경로로 로컬 실행 파일을 지정한다.
