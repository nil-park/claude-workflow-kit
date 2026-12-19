# agy-hook

`agy-hook`은 Antigravity의 압축 감지, 도구 차단, CLI 설정 동기화를 처리하는 Go 바이너리다. 개발 및 검증 전제는 [agy-hook 개발 문서](../development/agy-hook.md)에서 다룬다.

## 개요

- agy가 훅 명령으로 실행하는 단일 바이너리다.
- 대화에서 컨텍스트 압축을 감지하고 따르고 있던 스킬과 문서를 다시 읽도록 안내하는 시스템 메시지(재열람 메시지)를 1회 주입한다.
- 1회 실행 시 표준 입력(stdin)에서 JSON 객체 1개를 읽고 표준 출력(stdout)에 JSON 객체 1개를 출력한 뒤 종료한다.

## 지원 환경

- agy CLI, Antigravity IDE, Antigravity App을 지원한다.
  - 세 환경 모두 전역 `~/.gemini/config/hooks.json` 설정을 읽는다.
- 지원 운영체제: Windows, macOS, Linux

## 컨텍스트 압축

- `~/.gemini/config/hooks.json`의 `agy-hook` 항목 아래에 등록한다.
  - 대상 이벤트: `PreInvocation`, `PostInvocation`

```json
{
  "agy-hook": {
    "PreInvocation": [
      {
        "type": "command",
        "command": "\"<absolute path of the binary>\" compaction"
      }
    ],
    "PostInvocation": [
      {
        "type": "command",
        "command": "\"<absolute path of the binary>\" compaction"
      }
    ]
  }
}
```

- `compaction`은 두 이벤트에서 동일하게 동작한다. 기존 등록은 `/user-tools-bootstrap:bootstrap-agy-hook`으로 옮길 수 있다.

## 실행 흐름

```mermaid
sequenceDiagram
  participant A as agy
  participant H as agy-hook compaction
  participant T as transcript.jsonl

  A->>H: stdin (transcriptPath)
  H->>T: 세션 기록 읽기
  T-->>H: 체크포인트 및 이후 스텝
  alt 최신 체크포인트 이후에 식별 표식이 있는 경우
    H-->>A: stdout ({})
  else 그 외
    H-->>A: stdout (injectSteps)
  end
```

1. 표준 입력(stdin)에서 `transcriptPath`를 읽는다.
2. 세션 기록 파일(`transcript.jsonl`)을 한 줄씩 읽는다.
   - JSON으로 파싱되지 않는 줄은 건너뛴다.
3. `type`이 `CHECKPOINT`인 마지막 스텝(최신 체크포인트)을 찾는다.
   - 체크포인트가 없으면 `{}`를 출력한다.
4. 최신 체크포인트 이후에 위치한 스텝을 검사한다.
   - 조건에 부합하는 스텝이 존재하면 이미 처리된 체크포인트로 보아 `{}`를 출력한다.
     - 판정 기준: `"source": "SYSTEM_SDK"`, `"type": "SYSTEM_MESSAGE"`이고 `content`에 식별 표식이 포함된 스텝
   - 조건에 맞는 스텝이 없으면 재열람 메시지를 담은 `injectSteps`를 출력한다.
5. 식별 표식은 재열람 메시지의 첫 줄에 고정 문자열로 포함된다.
   - 체크포인트 스텝, 모델 응답, 도구 실행 결과는 식별 표식 검색 대상에서 제외한다.

## 출력

```json
{
  "injectSteps": [{ "systemMessage": { "systemMessage": "<reload message>" } }]
}
```

- 재열람 메시지 본문 (문구의 원본은 코드에 정의한다)
  - 첫 번째 줄: 식별 표식 `[agy-compaction-hook]`
  - 방금 컨텍스트 압축이 수행되었음을 안내한다.
  - 대화 중 로드하여 현재 따르고 있는 모든 스킬과 기준 문서를 원본 파일에서 다시 읽도록 지시한다.
  - `AGENTS.md`, `GEMINI.md`, 규칙, 에이전트 정의는 시스템 프롬프트에 속하므로 다시 읽을 필요가 없음을 명시한다.

## 압축 훅의 오류 처리

- 오류가 발생하면 `compaction`은 `{}`를 출력하고 종료 코드 0을 반환한다.
  - stdin이 JSON이 아니거나 `transcriptPath`가 비어 있는 경우
  - 세션 기록을 읽을 수 없는 경우
- 오류 원인은 stderr에 출력한다.

## 도구 차단과 설정 동기화

| 이벤트         | 실행 명령                               | 동작                                                                  |
| -------------- | --------------------------------------- | --------------------------------------------------------------------- |
| `PreToolUse`   | `agy-hook pre-tool-use --config <path>` | 개인 규칙 파일의 `permissions.deny`와 도구 인수를 비교한다.           |
| `SessionStart` | `agy-hook settings-sync pull`           | tracked 값을 로컬 설정에 적용한다. tracked에 없는 로컬 키는 보존한다. |
| `Stop`         | `agy-hook settings-sync push`           | 로컬 설정을 기준으로 tracked를 갱신한다.                              |

- 개인 차단 규칙 파일의 경로는 `--config`로 지정한다. 예시는 [부트스트랩 스킬](../../plugins/user-tools-bootstrap/skills/bootstrap-agy-hook/SKILL.md#6-도구-차단-등록)에 있다.
- 설정 동기화의 기본 파일은 `~/.gemini/antigravity-cli/settings.json`과 같은 디렉터리의 `tracked.settings.json`이다. `--tracked`와 `--local`로 경로를 지정할 수 있다.
- `--cli-only`는 이벤트의 `transcriptPath`에서 CLI 데이터 디렉터리를 식별한다. Antigravity App과 독립 실행형 IDE의 이벤트는 건너뛴다.
  - ACP 기반 통합은 CLI 데이터 디렉터리를 공유할 수 있다.
  - `transcriptPath`를 식별할 수 없으면 `pre-tool-use`가 `deny`를 반환한다.
- 최상위 `trustedWorkspaces`와 `model`(effort를 포함한 모델 이름)은 로컬에 보존한다. `pull`은 tracked에 있는 두 키를 무시하고 `push`는 tracked에서 두 키를 제거한다.
- agy가 직접 처리하는 `permissions` 키는 pull 시 병합하고, push 시 로컬 값을 사용한다.
- Claude Code의 `Read`, `Edit`, `Bash` 규칙을 agy의 파일 및 명령 도구에 적용할 수 있다.
  - `//`는 파일시스템 루트, `~/`는 사용자 홈, `/`는 규칙 파일 디렉터리를 가리킨다. 상대 패턴은 현재 디렉터리와 작업 공간에 적용한다.
  - 경로 구분자를 넘는 `**`를 지원한다. Windows에서는 `//c/**/.env`처럼 드라이브를 지정하거나 `//**/.env`로 모든 드라이브에 적용할 수 있다.
  - `Read`는 `read_file`을 차단한다. `Read(pattern)`은 일치하는 경로에서 `edit_file`과 `write_file`도 차단한다.
  - `Bash(...)`의 `*`는 명령 텍스트의 일부를 대신한다. 명령 줄과 따옴표 밖의 `&`, `|`, `;`, 줄바꿈으로 나눈 각 명령을 검사한다. 명령 앞의 환경 변수 할당과 명령 내부의 연속 공백은 입력에 있는 그대로 비교한다.
  - 중첩된 셸 구문과 `!` 경로 예외는 지원 범위에서 제외한다.
- `read_file($HOME/.ssh)`, `edit_file(@AGY_CWD@/**/.env)`, `command(regex:...)` 같은 agy 도구 규칙도 쓸 수 있다. `@AGY_REPO@`는 작업 공간과 현재 디렉터리에서 찾은 Git 루트에 적용한다.
- 규칙에 일치하거나 규칙 평가 도중 오류가 발생하면 `pre-tool-use`가 `{"decision":"deny","reason":"..."}`를 출력하고 종료 코드 0을 반환한다. 바이너리를 실행할 수 없거나 훅 시간이 초과되면 Antigravity는 도구 호출을 통과시킨다.
- 동기화한 설정은 대개 다음 세션부터 적용된다. 세션 도중 tracked 파일을 Git으로 갱신하면 다음 `Stop`이 로컬 값으로 덮어쓸 수 있다.
- `pull`은 tracked에 없는 로컬 키를 보존한다. tracked에서만 키를 지우면 다음 `push`가 복원하므로 세션을 닫고 양쪽 파일에서 지운다.
