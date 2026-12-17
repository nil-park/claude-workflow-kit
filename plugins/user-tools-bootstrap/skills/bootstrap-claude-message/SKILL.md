---
name: bootstrap-claude-message
description: >-
  agy 또는 Codex 세션이 Claude Code와 메시지를 주고받도록 claude-message 스킬을 설치한다.
  claude-queue가 PATH에 없으면 함께 설치한다.
disable-model-invocation: true
argument-hint: "[agy|codex]"
---

## 1. 설치 대상 확인

- 인수 `$ARGUMENTS`로 설치 대상을 정한다. 인수가 비어 있으면 `agy`를 선택한다.
- `agy`를 선택하면 `agy`가 `PATH`에 있거나 `~/.gemini/antigravity-cli/` 디렉터리가 존재하는지 확인한다.
- `codex`를 선택하면 `codex queue --help`가 성공하는지 확인한다. 명령을 사용할 수 없으면 사용자에게 `codex queue`를 지원하는 Codex CLI를 설치해 달라고 요청한다.
- 그 밖의 인수를 받으면 지원하는 인수를 안내하고 설치를 중단한다.

## 2. `claude-queue` 확인 및 설치

`claude-queue`가 `PATH`에 있는지 확인한다.

- `claude-queue`가 이미 `PATH`에 있으면 그 바이너리를 사용한다.
  - Codex용 스킬을 설치할 때는 `claude-queue send -h`의 `-handshake` 설명에서 Codex 지원 여부를 확인한다. 도움말은 종료 코드가 0이 아니어도 출력된다.
  - Codex를 지원한다는 설명이 없으면 기존 바이너리가 있는 디렉터리를 `GOBIN`으로 지정하고 아래 명령으로 업데이트한다.
- `claude-queue`가 `PATH`에 없으면:
  1. 바이너리를 설치할 디렉터리를 사용자와 합의한다. `~/.local/bin`을 제안하며, `PATH`에 들어 있는 디렉터리여야 한다. 디렉터리가 없으면 생성한다.
  2. 합의한 디렉터리에 `claude-queue` 바이너리를 설치한다. `go`가 없으면 사용자에게 설치를 요청한다.

```bash
GOBIN=<bin-dir의 절대 경로> go install github.com/nil-park/claude-workflow-kit/claude-queue@latest
```

Codex용으로 바이너리를 설치하거나 업데이트했다면 `claude-queue send -h`에서 Codex 지원을 다시 확인한다. 도움말에 Codex 핸드셰이크 지원이 여전히 표시되지 않으면 스킬 설치를 중단하고, 설치된 바이너리에서 Codex 핸드셰이크를 사용할 수 없다고 보고한다.

## 3. `claude-message` 스킬 설치

이 스킬이 로드될 때 시스템이 알려주는 베이스 디렉터리(`Base directory for this skill`)에서 `claude-message.md`를 읽고, 설치 대상에 맞는 경로에 쓴다. 기존 파일이 있으면 덮어쓴다.

| 설치 대상 | 설치 경로                                                  |
| --------- | ---------------------------------------------------------- |
| `agy`     | `~/.gemini/antigravity-cli/skills/claude-message/SKILL.md` |
| `codex`   | `~/.agents/skills/claude-message/SKILL.md`                 |

## 4. 결과 보고

- 설치한 스킬 경로를 보고한다.
- `claude-queue`를 설치하거나 업데이트했는지, 기존 바이너리를 사용했는지 보고한다.
- 설치 후 새로 여는 세션에서 스킬을 사용할 수 있다고 안내한다.
