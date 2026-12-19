# 로컬 플러그인 마켓 예제

[English](README.md) · [문서 목록](../../docs/README.ko.md)

POSIX 셸 프로그램 두 개로 [카탈로그](marketplace.json)와 플러그인에 전달되는 인수를 확인한다.
매니페스트는 상대 경로로 프로그램을 찾으므로 복사할 때 폴더 구조를 유지한다.

설치한 뒤 아래 명령을 각각 실행해 본다. 클라이언트에서 `count`를 호출할 때도
`"one argument"`를 값 하나로 전달하면 터미널에서와 같은 결과가 나온다.

| 프로그램 | 실행 예시 | 결과 |
| --- | --- | --- |
| [hello](hello/dk-hello) | `dk hello Ada` | `Hello, Ada!` |
| [count](count/dk-count) | `dk count "one argument" two` | `2` |

[로컬에서 따라 하기](../../docs/marketplaces.ko.md#로컬에서-따라-하기)로 임시 홈에서 마켓을 사용해 본다.
[마켓 작성법](../../docs/publishing.ko.md)에서는 카탈로그를 다시 만들고 로컬 경로를
릴리스 파일로 교체한 뒤 새 해시를 계산하는 방법을 설명한다.
