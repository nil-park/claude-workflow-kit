# mem4j 개발

이 문서는 `mem4j`의 개발 전제와 플랫폼 제약을 정리한다. 아키텍처는 [mem4j 기억 그래프](../architecture/mem4j-memory-graph.md)와 [mem4j 실행 구조](../architecture/mem4j-runtime.md)에서 다룬다.

## 환경별 접근 방식

- CLI 환경에서는 각 CLI가 제공하는 훅을 사용한다.
- Claude 웹과 Gemini 웹 환경에서는 에이전트가 자율적으로 기억에 접근한다.

## CLI 훅 비교

아래 표는 Claude Code 2.1.328 훅 스펙 문서와 agy 훅 스펙 문서(2026-11-19 확인)에 근거한다.

| 항목                             | Claude Code                                                                                                 | agy                                                                                                                                                         |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SessionStart`에서 CLI 명령 실행 | 가능. `type: "command"`로 셸 명령을 실행하며, 출력은 첫 프롬프트 전에 컨텍스트로 들어간다.                  | 가능. 핸들러는 `type: "command"`만 지원하며, 출력의 `injectSteps`가 세션 시작 시 대화에 삽입된다.                                                           |
| 사용자 프롬프트 제출 시점 훅     | `UserPromptSubmit`: 프롬프트 제출 직후 Claude 처리 전에 실행된다. 컨텍스트 추가와 프롬프트 차단이 가능하다. | 전용 이벤트 없음. `PreInvocation`이 프롬프트 직후를 포함한 매 모델 호출 전에 실행되며, 입력에 `lastUserInput`이 포함된다. 스텝 주입과 호출 중단이 가능하다. |
| 컨텍스트 압축 뒤 `SessionStart`  | `source: "compact"`로 `SessionStart`가 다시 실행된다.                                                       | 다시 실행되지 않는다.                                                                                                                                       |

## 훅 전제와 플랫폼 제약

- Claude Code `additionalContext` 제약
  - 길이가 10,000자를 넘으면 Claude Code가 텍스트를 세션 디렉터리 파일로 저장하고 앞 2,000자 미리보기와 경로만 전달한다.
  - `claude-session-start`는 출력이 9,000자를 넘으면 상시 지침 본문을 생략하고 `mem4j instruction recall -state`로 능동 조회하라는 안내만 주입한다.
  - 시스템 명령어 형식의 문구는 프롬프트 인젝션 방어를 유발할 수 있으므로, 훅 출력 머리말은 출처와 사실을 밝히는 서술형으로 작성한다.
  - `~/.claude/CLAUDE.md`와 `~/.gemini/GEMINI.md`에 `<!-- mem4j:start -->`와 `<!-- mem4j:end -->` 관리용 마커 블록으로 `mem4j` 훅 신뢰 선언과 기본 탐색·정정 안내를 배치한다.
- `agy` `PreInvocation` 중복 호출 방지
  - 한 턴 안에서 도구를 여러 번 호출하면 `PreInvocation`도 매 호출마다 실행된다.
  - `agy-pre-invocation`은 세션 상태 파일(`mem4j-state.json`)에 마지막으로 처리한 사용자 입력 위치를 기록해, 같은 턴의 후속 모델 호출에서는 리마인더 조회를 건너뛴다.
  - `agy-pre-invocation`은 압축 뒤에 복원되지 않는 instant 지침 성격에 맞춰 `ephemeralMessage`로 주입한다.
- 세션 상태 파일 경로와 폴백
  - Claude Code는 훅 stdin의 `scratchpad_dir` 아래 `mem4j-state.json`을, `agy`는 `artifactDirectoryPath` 아래 `scratch/mem4j-state.json`을 사용한다.
  - 해당 디렉터리 필드가 비어 있는 환경에서는 `~/.config/mem4j/state/<세션ID>.json`으로 폴백한다.
  - 세션 시작 시 기본 폴백 디렉터리에서 현재 세션 파일을 제외하고 7일 넘게 수정되지 않은 `.json`과 `.mem4j-state-*.tmp` 파일을 정리한다.
  - 상태 파일 쓰기는 반쯤 쓰인 JSON이 읽히지 않도록 임시 파일 작성 뒤 이름 바꾸기로 교체한다(짧은 재시도 포함).
  - Claude Code는 컴팩션 뒤 `SessionStart`가 다시 실행될 때 상태 파일의 기존 업무 스코프를 그대로 이어받아 상시 지침을 복원한다.
- `agy` 컴팩션 뒤 복원
  - `agy`는 컨텍스트 압축 뒤에 `SessionStart`를 다시 호출하지 않는다.
  - 대신 `agy-pre-invocation`이 `transcript.jsonl`의 `CHECKPOINT` 수 증가를 감지한다.
  - 새 체크포인트가 감지되면 `mem4j-state.json`의 활성 스코프 기준으로 상시 지침과 스코프 목록을 `systemMessage`로 재주입한다.
- 스코프 선택 방식
  - 훅은 그래프의 `Scope` 링크를 일괄 자동 확장하지 않고, `config.json`과 세션 상태 파일에 명시된 스코프만 활성 스코프로 사용한다.
  - 에이전트는 첫 프롬프트와 작업 전환 시점에 `SessionStart`가 주입한 전체 `Scope` 목록이나 `mem4j scope list`를 확인해 필요한 업무 스코프를 선택한다.
  - 선택한 스코프는 `mem4j instruction recall -state <상태 파일> -scope <이름>`으로 활성화한다.
- 프롬프트 단독 질의의 한계
  - 프롬프트 훅은 현재 프롬프트만 임베딩해 질의로 사용한다.
  - "이거 왜 안됨?"처럼 앞선 대화에 의존하는 프롬프트에는 대상을 가리키는 어휘가 없어, 트랜스크립트에서 맥락을 추출하지 않으면 관련 기억을 조회할 수 없다.
  - 이 경우 모든 `description`이 올바르더라도 현재 작업과 무관한 항목이 주입될 수 있다.
  - 임베딩 전에 트랜스크립트 맥락으로 프롬프트 질의를 보완하는 질의 증강(query augmentation)은 #100에서 다룬다.
- 프롬프트 실행 로그와 쿼리 병렬화
  - 프롬프트 훅은 단일 쿼리 임베딩으로 `Reminder`·`Statement`·`Event` 세 읽기 쿼리를 병렬 실행해 대기 시간을 줄인다.
  - 프롬프트 길이 필터(기준은 [실행 구조 문서](../architecture/mem4j-runtime.md#훅-연동과-로컬-설정) 참고)와 조회 결과는 `~/.config/mem4j/hook.log`에 JSONL 형식으로 기록한다.
  - `hook.log`가 5MB를 넘으면 `hook.log.1`로 교체한 뒤 새 파일에 기록하며, 로그 쓰기가 실패해도 훅 동작은 중단하지 않는다.
  - 이벤트, 필터 통과 여부, 활성 스코프, 매칭 키 목록, 최고 유사도 점수, 소요 시간, 오류를 남겨 `threshold` 조정 근거로 사용한다.
- 타임아웃과 장애 허용
  - `mem4j hook`은 내부 실행 타임아웃을 10초로 설정해, 외부 API가 지연되더라도 세션 입력 대기가 길어지지 않게 제한한다.
  - 설정·자격 증명·네트워크 오류가 발생해도 종료 코드 0과 빈 응답을 반환한다.
- Claude Code 상태 파일 잠금과 중복 주입 방지
  - 병렬 도구 호출로 `PostToolUse`가 동시에 실행될 수 있으므로, 상태 파일 갱신은 `<상태 파일>.lock`을 `O_CREATE|O_EXCL`로 생성해 직렬화한다.
  - 잠금은 짧은 재시도와 총 대기 상한을 적용하며, 오래된 잠금 파일은 제거하고 잠금 획득에 실패하면 상태 쓰기만 건너뛴 채 주입을 계속한다.
  - 주입한 항목의 키는 유형 접두사(`reminder:`, `statement:`, `event:`)를 붙여 상태 파일에 기록하고, 이미 기록된 항목은 다시 주입하지 않는다.
  - 누적된 키는 `source: "compact"`인 `SessionStart`에서 초기화한다.
- Claude Code 알림 파일과 소비 방식
  - 알림 파일은 상태 파일과 같은 디렉터리의 `mem4j-notifications.jsonl`이며, 각 줄은 `{"ts": "<UTC RFC3339>", "text": "<알림 문구>"}` 형식이다.
  - `claude-user-prompt`는 파일을 고유한 임시 이름으로 바꾼 뒤 읽고 삭제해 기록 프로세스와의 경합을 피한다.
  - 짧은 프롬프트에서도 미전달 알림이 있으면 알림 블록만 주입한다.
- 도구 호출 식별자와 턴 기록
  - `claude-post-tool-use`는 그래프를 조회하지 않고 도구 호출에서 식별자를 추출해 턴 상태에 기록한다.
  - 대상은 파일 도구의 `file_path`·`notebook_path`(상대 경로와 파일명)와 `Bash` 호출의 명령어 단어다.
  - 3자 미만 문자열과 공통 셸 명령은 제외한다.
  - `claude-stop`은 `last_assistant_message`의 단일 백틱 인라인 코드(3~200자)를 턴 식별자와 합친다.
  - 합친 턴 기록은 `~/.config/mem4j/turns/<세션ID>.jsonl`에 한 줄씩 덧붙인다.
  - 다른 `Stop` 훅이 응답을 차단해 턴이 이어지면 같은 턴 번호로 기록이 여러 줄 남을 수 있으며, 마지막 줄이 최종 응답에 해당한다.
- Claude Code 동기 판정 필터링과 분리된 재작성 워커
  - `claude-user-prompt`는 원문 임베딩 회상 뒤 이미 주입된 키를 제외하고, 남은 `Statement`·`Event` 후보를 판정 모델에 넘긴다.
    - 후보가 없더라도 질의 재작성 여부를 판정해야 하므로 판정 모델을 호출한다.
    - `Reminder`는 판정 필터를 거치지 않고 회상된 그대로 주입한다.
  - 판정 모델은 `claude -p --model haiku`로 실행하며, 훅 비활성화·도구 없음·`--strict-mcp-config`·세션 비저장 조건과 20초 타임아웃을 적용한다.
    - 입력은 표준 입력으로 활성 스코프, 현재 프롬프트, `1..n` 번호를 붙인 후보 목록을 전달한다.
    - `--output-format json`과 `--json-schema`로 `keep`(유지할 번호 배열)과 `rewrite`(불리언)를 받는다.
    - 판정이 실패하거나 시간 초과하면 장애 허용 규칙에 따라 후보 전체를 필터 없이 주입하고 재작성하지 않는다.
  - 상태 파일에는 실제로 주입된 키만 기록한다.
  - `rewrite`가 참이고 메인 모델을 알 수 있으면 상태 파일 옆에 작업 파일(`mem4j-rewrite-job-*.json`)을 쓴다.
    - 숨김 서브커맨드 `mem4j hook claude-rewrite-worker <작업 파일>`을 분리된 프로세스로 시작하고 즉시 반환한다.
    - 분리된 프로세스는 Windows에서 `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`으로, 그 외 OS에서 `Setsid`로 실행한다.
    - 표준 입출력은 연결하지 않으며 로그는 `hook.log`에 기록한다.
    - 메인 모델은 트랜스크립트에서 마지막 비-사이드체인 `assistant` 항목의 `message.model`을 우선 사용하고, 없으면 상태 파일의 `model`로 폴백한다.
  - 재작성 워커는 시작 시 작업 파일을 삭제하고 `claude -p --resume <세션ID> --fork-session --model <메인 모델>`(타임아웃 90초)로 질의를 재작성한다.
    - 훅 실행 시점에 현재 프롬프트가 트랜스크립트에 아직 없을 수 있으므로, 역할 지침과 현재 프롬프트 원문을 첫 사용자 메시지로 전달한다.
    - 재작성 질의로 회상한 뒤 이미 주입된 키를 제외하고, 새 `Statement`·`Event` 후보를 판정 모델로 다시 선별한다(`rewrite` 필드는 무시한다).
    - 남는 항목이 있으면 상태 파일 옆 `mem4j-async-recall.json`에 임시 파일 작성 뒤 이름 바꾸기로 저장한다.
  - `claude-post-tool-use`는 식별자 기록 뒤에 `mem4j-async-recall.json`을 읽으며, 저장소나 네트워크에는 접근하지 않는다.
    - 파일의 턴 번호가 현재 턴과 다르면 삭제하고 아무것도 출력하지 않는다.
    - 턴 번호가 일치하면 상태 잠금 하에 중복 주입 필터를 적용한 뒤 파일을 삭제하고 `PostToolUse` `additionalContext`로 주입한다.
    - 잠금 획득에 실패하면 잠금 없이 읽은 상태로 필터링해 출력한다.
  - `claude-user-prompt`는 새 턴을 시작할 때 이전 턴에서 남은 `mem4j-async-recall.json`을 삭제한다.
  - 추후 실사용 분석을 위해 `hook.log`에 판정과 워커 실행 내역을 기록한다.
    - `claude-user-prompt`: `judgeCandidates`, `judgeKept`, `judgeDropped`, `rewrite`, `workerStarted`, `judgeMs`
    - `claude-rewrite-worker`: `rewrittenQuery`, `judgeCandidates`, `judgeKept`, `judgeDropped`, `resultWritten`, `rewriteMs`, `recallMs`, `judgeMs`

## 워커 세션 분기

- 아래 전제는 [워커 세션 분기 실험](../experiments/mem4j-worker-fork-cache.md)의 측정 결과에 근거한다.
- 워커는 `claude -p --resume <메인 세션 ID> --fork-session`으로 메인 세션을 분기해 실행한다.
  - 메인 세션과 같은 모델로 실행하면 메인 세션의 프롬프트 캐시를 읽는다.
  - 모델을 바꾸면 캐시가 무효화된다.
- 분기 세션은 원본 세션에 기록된 시스템 프롬프트 스냅숏을 그대로 사용한다.
  - `--append-system-prompt`와 `--system-prompt`는 오류 없이 무시된다.
  - `--system-prompt-snapshot off`로 스냅숏을 끄면 캐시가 무효화된다.
  - 캐시를 유지하면서 워커에 역할 지침을 주려면 분기 세션의 첫 사용자 메시지로 전달해야 한다.
- 도구 사용을 제한하는 방법에 따라 캐시 유지 여부가 다르다.
  - `--tools`로 도구를 지정하거나 `--settings`로 `PreToolUse` 훅을 추가하면 캐시가 유지된다.
  - `--disallowedTools`나 `permissions.deny`로 도구를 금지하면 캐시가 무효화된다.
- 분기 세션에서도 메인 세션과 같은 훅이 실행된다.

## 훅 스모크 테스트

- `mem4j hook` 각 서브커맨드에 샘플 stdin JSON을 파이프로 넘겨 출력 JSON 형식을 확인한다.
  - 짧은 입력(`"응"`, `"ping"`)에서 임베딩 호출 없이 빈 응답이 나오는지 확인한다.
  - `agy-pre-invocation`에 같은 `conversationId`와 `lastUserInput`을 두 번 연속 넘겨 두 번째 호출이 건너뛰어지는지 확인한다.
- 실제 Claude Code와 `agy` 세션에서 `SessionStart` 주입 내용이 프롬프트 인젝션 경고 없이 정상 수용되는지 확인한다.
