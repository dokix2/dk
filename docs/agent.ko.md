# 에이전트 콘텐츠 연결하기

[English](agent.md) · [문서 목록](README.ko.md)

[AI와 처음 컴퓨터를 설정](agent-setup.ko.md)할 때는 dk 본체로 시작한다.
새 대화에서도 클라이언트가 같은 지침을 읽게 하려면 `agent` 플러그인으로 스킬을 연결할 수 있다.

도구 버전을 비교할 때는 [dk 스킬 예제](https://github.com/dokix2/dk-plugins/blob/main/examples/dk-skill/README.ko.md)를,
대화 내용을 정리할 때는 아래 인수인계 예제를 참고한다. Codex, Claude Code와 Antigravity에서
Git 원본 하나를 공유하면서 스킬마다 연결할 클라이언트를 고를 수 있다.

## 프로그램 설치하기

[공개 마켓에서 agent를 설치](https://github.com/dokix2/dk-plugins/blob/main/docs/agent-setup.ko.md)한다.
마켓 등록과 프로그램 설치, 두 계획을 차례로 확인한다.
이미 설치했다면 버전과 연결 상태부터 살펴본다.

```sh
dk agent --version
dk agent status
```

처음 설치한 직후에는 명령을 사용할 수 있고 클라이언트 파일은 아직 바뀌지 않은 상태다.

## 스킬 연결하기

[첫 스킬 만들기](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.ko.md#첫-스킬-만들기)를
따라 `agent-market.json`과 스킬 하나가 있는 Git 저장소를 만든다.
[클라이언트에 연결하기](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.ko.md#클라이언트에-연결하기)에서
원본을 등록하고 스킬을 받을 클라이언트를 고른다. 훅은 자동으로 실행될 수 있고
MCP 연결은 프로그램을 시작하거나 서버에 접속할 수 있다. 켜기 전에 실행할 프로그램과 인수를 확인한다.

## 변경 사항 반영하기

| 달라진 것 | 할 일 |
| --- | --- |
| 스킬 원본 | 작성자가 [새 콘텐츠 버전](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.ko.md#변경-사항-공유와-해제)을 올리면 각 컴퓨터에서 `dk agent sync skill/brief`로 미리 본다. |
| 연결할 클라이언트 | Codex에서만 해제하려면 `dk agent remove skill/brief --target codex`로 미리 본다. 다른 클라이언트의 사본과 원본은 남는다. 다시 연결할 때는 `install`을 쓴다. |
| 플러그인 실행 파일 | [카탈로그를 갱신하고 업데이트를 확인한다](marketplaces.ko.md#새로-고침과-업데이트-이전-버전-복원). 출처가 바뀌면 [마켓 이전 절차](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.ko.md#프로그램을-다른-마켓으로-옮기기)를 따른다. |
| 로컬 편집이나 일부만 적용된 항목 | `dk agent status skill/brief`로 확인한다. 직접 편집한 내용을 보관하고 원본에 반영할 부분을 정한다. 남은 대상만 다시 시도한다. |

dk가 관리하는 파일은 [클라이언트별 관리 범위](agent-architecture.ko.md#클라이언트별-관리-범위)에서 확인한다.
