# mem4j 워커 세션 분기의 프롬프트 캐시

- 메인 세션을 `claude -p --resume <ID> --fork-session`으로 분기할 때 플래그별로 프롬프트 캐시가 유지되는지 측정했다.
- Claude Code 2.1.333에서 2026-12-01에 측정했다.
- 측정 결과에서 정리한 전제는 [mem4j 개발 문서](../development/mem4j.md#워커-세션-분기)에서 다룬다.

## 측정 방법

- 기준 세션은 Haiku로 만든 2턴 세션이며, 첫 프롬프트에 `docs/architecture/*.md` 전문을 넣었다.
  - 두 번째 턴까지 캐시된 앞부분은 58,486토큰이다.
- 변형마다 기준 세션을 새로 분기하고, "확인" 한 단어로 답하라는 같은 프롬프트를 보냈다.
- `--output-format json` 출력의 `usage`에서 캐시 읽기와 캐시 생성 토큰 수를 확인했다.
  - 캐시 읽기가 58,486이면 적중, 0이면 무효화로 판정했다.

```bash
claude -p --output-format json --model haiku \
  --resume <기준 세션 ID> --fork-session [변형 플래그] -- "<프롬프트>"
```

## 변형별 결과

| 변형                 | 플래그                                                | 캐시 읽기 | 캐시 생성 | 판정   |
| -------------------- | ----------------------------------------------------- | --------- | --------- | ------ |
| 기본 분기            | 없음                                                  | 58,486    | 3,930     | 적중   |
| 시스템 프롬프트 추가 | `--append-system-prompt`                              | 58,486    | 3,928     | 적중   |
| 시스템 프롬프트 교체 | `--system-prompt`                                     | 58,486    | 3,927     | 적중   |
| 스냅숏 끄고 추가     | `--system-prompt-snapshot off --append-system-prompt` | 0         | 62,096    | 무효화 |
| 도구 금지            | `--disallowedTools "Edit Write"`                      | 0         | 61,486    | 무효화 |
| 권한 거부 규칙       | `--settings`의 `permissions.deny: ["Write"]`          | 0         | 약 61,800 | 무효화 |
| 사용 도구 지정       | `--tools "Bash,Read"`                                 | 58,486    | 6,318     | 적중   |
| 다른 모델            | `--model sonnet`                                      | 0         | 62,613    | 무효화 |
| effort 변경          | `--effort low`                                        | 58,486    | 3,930     | 적중   |
| 훅 비활성화          | `--settings '{"disableAllHooks":true}'`               | 58,486    | 507       | 적중   |
| MCP 서버 제외        | `--strict-mcp-config`                                 | 58,486    | 4,326     | 적중   |
| `PreToolUse` 훅 추가 | `--settings <훅 설정 파일>`                           | 58,486    | -         | 적중   |

- 권한 거부 규칙과 `PreToolUse` 훅 변형은 도구 호출이 있어 요청이 두 번 나갔으므로, 첫 요청 기준으로 판정했다.
- 대화형 Opus 세션을 같은 모델로 분기했을 때 캐시 읽기는 174,293토큰, 캐시 생성은 4,779토큰이었다.
- 생성된 캐시는 모두 `ephemeral_1h`(1시간 TTL)로 기록되었다.

## 함께 관찰한 동작

- 시스템 프롬프트에 추가한 "갈무리 워커" 문구가 있는지 묻자 분기 세션은 "없음"으로 답했다.
- `--tools "Bash,Read"`로 분기한 세션의 도구 목록에서 `Edit`와 `Write`는 빠지지 않았다.
  - 같은 분기 세션은 `Write` 호출 요청을 비활성화를 이유로 거부했다.
- `--settings`로 추가한 `PreToolUse` 훅이 `Write` 호출을 차단했고, 차단된 호출은 출력의 `permission_denials`에 기록되었다.
- 훅 비활성화 변형과 비교하면, 사용자 설정의 mem4j 훅 주입 때문에 분기할 때마다 캐시 생성이 약 3,400토큰 늘었다.
- `--bare`로 분기하면 OAuth 자격 증명을 읽지 않아 구독 계정에서는 "Not logged in"으로 실행되지 않았다.

## 훅 비활성화와 도구 제한 조합

- 분기 세션의 훅을 모두 끈 상태에서 워커가 `mem4j` 명령만 실행할 수 있는지 측정했다.
- `disableAllHooks`와 `PreToolUse` 가드 훅을 같은 `--settings`에 넣으면 가드 훅도 함께 꺼진다.
  - 이 조합으로 분기한 세션은 `Write` 호출 요청대로 파일을 만들었다.
- 훅을 끈 상태에서는 아래 플래그 조합으로 도구를 제한했다.

```bash
claude -p --resume <기준 세션 ID> --fork-session --model haiku \
  --settings '{"disableAllHooks":true}' \
  --tools "Bash" --allowedTools "Bash(mem4j *)" --permission-mode dontAsk -- "<프롬프트>"
```

| 요청                          | 결과                                         |
| ----------------------------- | -------------------------------------------- |
| 도구 없이 "확인" 답변         | 캐시 읽기 59,071토큰으로 적중                |
| `mem4j scope list` 실행       | 실행됨                                       |
| `echo ok > probe-d2.txt` 실행 | 거부됨(`permission_denials`에 명령이 기록됨) |
| `Write`로 파일 작성           | 거부됨(`--tools`에 없는 도구)                |

- 같은 조합에서 `--permission-mode`를 지정하지 않으면 `echo ok > probe-c2.txt`가 실행되었다.
  - 측정한 PC의 사용자 설정은 `defaultMode`가 `auto`여서, 허용 목록에 없는 명령도 자동 승인되었다.
  - `--permission-prompts none`을 함께 지정했을 때도 결과는 같았다.

## `--json-schema`와 `--no-session-persistence` 영향

- 2026-12-02에 같은 PC의 Claude Code CLI로 측정했다.
- 실사용 `hook.log`에서 짧은 단일 턴 갈무리 3회가 각각 232,852, 240,262, 240,726토큰을 새로 캐시했다.
  - 메인 세션 전체를 매번 새로 캐시해, 메인 세션 캐시와 직전 분기 캐시 어느 쪽도 재사용되지 않았다.
- 기준 세션은 아래 갈무리 워커 플래그로 만든 Haiku `claude -p` 세션이며, 첫 프롬프트에 `mem4j-runtime.md`와 `mem4j.md`를 넣어 30,889토큰을 캐시했다.

```bash
claude -p --model haiku --settings '{"disableAllHooks":true}' \
  --tools "Bash" --allowedTools "Bash(mem4j *)" \
  --permission-mode dontAsk --output-format json
```

- 각 변형은 같은 플래그에 변형 플래그만 더해 분기하고 `"Reply with exactly: ok"`로 호출했으며, 최상위 `usage`를 기록했다.

| 변형                       | 캐시 읽기 | 캐시 생성 | API 호출 수 |
| -------------------------- | --------- | --------- | ----------- |
| 대조군(추가 플래그 없음)   | 26,609    | 4,984     | 1           |
| `--json-schema <스키마>`   | 31,027    | 32,448    | 3           |
| `--no-session-persistence` | 31,593    | 0         | 1           |
| 둘 다 지정                 | 63,475    | 0         | 3           |
| 대조군 재실행              | 31,593    | 0         | 1           |

- `--json-schema`는 첫 호출에서 캐시된 앞부분을 무효화해 전체 컨텍스트(약 31k토큰)를 새로 캐시했다.
  - 구조화 출력용 도구 호출이 덧붙어 API 호출 수도 1회에서 3회로 늘었다.
- `--no-session-persistence`는 캐시를 유지했다.
- "둘 다 지정" 변형이 적중한 것은 직전 `--json-schema` 분기와 도구 목록·대화가 완전히 같았기 때문이다.
  - 메인 세션의 캐시를 재사용한다는 근거는 아니다.

## 측정하지 않은 항목

- 분기 세션의 `Stop` 훅이 갈무리 워커를 다시 실행해 재귀가 생기는지
- 메인 세션이 더 자란 뒤에 연속으로 분기한 워커끼리 캐시를 재사용하는지(동일 대화·도구 목록의 연속 분기는 위 측정에서 재사용을 확인함)
- 역할 지침을 받은 분기 세션이 메인 작업을 이어 하지 않고 갈무리 역할만 수행하는지
