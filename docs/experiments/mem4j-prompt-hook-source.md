# mem4j 프롬프트 훅 입력의 출처 구분

- `UserPromptSubmit` 훅 입력만으로 사용자가 직접 입력한 프롬프트와 다른 세션이 보낸 메시지(peer 메시지)를 구분할 수 있는지 측정했다.
- Claude Code 2.1.333에서 2026-12-01에 측정했다.

## 측정 방법

- `UserPromptSubmit` stdin을 파일에 저장하는 훅을 `--settings`로 지정해 백그라운드 세션(`claude --bg`)을 띄웠다.
- 아래 두 입력을 이 백그라운드 세션에 한 번씩 보내고, 저장된 stdin을 비교했다.
  - 세션을 시작할 때 넘긴 프롬프트
  - 다른 Claude Code 세션이 `SendMessage`로 보낸 메시지
- agy 세션이 보낸 메시지는 stdin을 저장하지 않았다.
  - 대신 같은 날 agy 세션과 메시지를 주고받은 Claude Code 세션의 트랜스크립트로 형식을 확인했다.

## 결과

### 훅 입력의 키

- 두 입력의 키 구성은 같았다.

| 키                | 스펙 문서 기재 | 값                             |
| ----------------- | -------------- | ------------------------------ |
| `session_id`      | 있음           | 세션 ID                        |
| `transcript_path` | 있음           | 트랜스크립트 경로              |
| `cwd`             | 있음           | 작업 디렉터리                  |
| `permission_mode` | 있음           | `auto`                         |
| `hook_event_name` | 있음           | `UserPromptSubmit`             |
| `prompt`          | 있음           | 입력 원문                      |
| `session_title`   | 있음           | 세션 이름이 있을 때만 들어온다 |
| `prompt_id`       | 없음           | 입력마다 다른 UUID             |
| `scratchpad_dir`  | 없음           | 세션 전용 scratchpad 경로      |

- 출처를 나타내는 키는 없으며, 두 입력은 `prompt` 값으로만 구분된다.

### peer 메시지의 `prompt` 형식

- Claude Code 세션이 보낸 메시지는 `prompt`가 `<cross-session-message>` 태그로 시작한다.

```text
<cross-session-message from="<소켓 경로>" from-name="<보낸 세션 이름>" from-mode="prompting">
<메시지 본문>
</cross-session-message>
```

- 트랜스크립트에는 태그 앞에 `Another Claude session sent a message:` 머리말이 붙지만, 훅 입력에는 이 머리말이 없다.
- agy 세션이 보낸 메시지도 트랜스크립트에서 같은 태그로 감싸여 있었다.
  - 첫 메시지의 본문은 전부 회신 명령과 환경 변수(`ANTIGRAVITY_CSRF_TOKEN` 포함)를 안내하는 문구였다.
  - 이후 메시지는 작업 내용만 담고 있었다.

### 트랜스크립트의 출처 필드

- 트랜스크립트의 사용자 항목에는 출처가 구조화된 필드로 기록된다.

| 필드           | 직접 입력 | peer 메시지           |
| -------------- | --------- | --------------------- |
| `origin.kind`  | `human`   | `peer`                |
| `promptSource` | `typed`   | `system`              |
| `turnOrigin`   | `human`   | `peer`                |
| `origin.body`  | 없음      | 태그를 뺀 메시지 본문 |

- 백그라운드 작업 완료 알림은 `origin.kind`가 `task-notification`으로 기록되었다.

### 훅 실행 여부

- peer 메시지가 도착할 때마다 mem4j `UserPromptSubmit` 훅이 실행되어 회상 블록을 주입했다.
  - `~/.config/mem4j/hook.log`에 메시지 도착 시각마다 `claude-user-prompt` 이벤트가 기록되었다.
  - `hook.log`에는 프롬프트 원문이 기록되지 않는다.
- agy 메시지 래퍼가 섞인 프롬프트로 회상하면, 무관한 기억이 0.80 안팎의 점수로 주입되었다.

## 측정하지 않은 항목

- agy 세션이 보낸 메시지의 훅 stdin 원문
- 훅이 실행되는 시점에 트랜스크립트에 현재 입력의 항목이 이미 기록되어 있는지
- 예약 작업과 백그라운드 서브에이전트 보고가 훅 입력에서 어떤 `prompt` 형식으로 들어오는지
