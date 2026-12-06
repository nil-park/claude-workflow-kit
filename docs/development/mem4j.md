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
  - 훅과 워커 로그는 세션 ID가 있으면 `~/.config/mem4j/logs/<세션 ID>.jsonl`에, 없으면 `~/.config/mem4j/hook.log`에 JSONL 형식으로 기록한다.
    - `agy` 훅은 `conversationId`를 파일 이름으로 사용한다.
  - 공용 `hook.log`는 5MB를 넘으면 `hook.log.1`로 교체하며, 세션별 로그 파일에는 회전과 크기 상한을 적용하지 않는다.
    - 로그 쓰기가 실패해도 훅 동작은 중단하지 않는다.
  - 이벤트, 턴 번호, 필터 통과 여부, 활성 스코프, 매칭 키 목록, 최고 유사도 점수, 소요 시간, 오류를 남겨 `threshold` 조정 근거로 사용한다.
    - 프롬프트 길이 필터 기준은 [실행 구조 문서](../architecture/mem4j-runtime.md#훅-연동과-로컬-설정)를 참고한다.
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
  - 프롬프트 전체가 `<cross-session-message>` 블록(다른 세션에서 온 메시지)이면 회상·판정·알림 전달을 건너뛰고 알림 파일과 보류 파일을 유지한다.
    - 턴 번호와 프롬프트는 상태 파일에 그대로 기록한다.
- 도구 호출 식별자와 턴 기록
  - `claude-post-tool-use`는 그래프를 조회하지 않고 도구 호출에서 식별자를 추출해 턴 상태에 기록한다.
  - 대상은 파일 도구의 `file_path`·`notebook_path`(상대 경로와 파일명)와 `Bash` 호출의 명령어 단어다.
  - 3자 미만 문자열과 공통 셸 명령은 제외한다.
  - `claude-stop`은 `last_assistant_message`의 단일 백틱 인라인 코드(3~200자)를 턴 식별자와 합친다.
  - 합친 턴 기록은 `~/.config/mem4j/turns/<세션ID>.jsonl`에 한 줄씩 덧붙인다.
  - 다른 `Stop` 훅이 응답을 차단해 턴이 이어지면 같은 턴 번호로 기록이 여러 줄 남을 수 있으며, 마지막 줄이 최종 응답에 해당한다.
- Claude Code 동기 판정 필터링과 분리된 보강 검색 워커
  - `claude-user-prompt`는 원문 임베딩 회상 뒤 이미 주입된 키를 제외하고, 남은 `Statement`·`Event` 후보를 판정 모델에 넘긴다.
    - 후보가 없더라도 보강 검색 필요 여부를 판정해야 하므로 판정 모델을 호출한다.
    - `Reminder`는 판정 필터를 거치지 않고 회상된 그대로 주입한다.
  - 판정 모델은 `claude -p --model haiku`로 실행하며, 훅 비활성화·도구 없음·`--strict-mcp-config`·세션 비저장 조건과 20초 타임아웃을 적용한다.
    - 입력은 표준 입력으로 활성 스코프, 현재 프롬프트, `1..n` 번호를 붙인 후보 목록을 전달한다.
    - `--output-format json`과 `--json-schema`로 `keep`(유지할 번호 배열)과 `augment`(불리언)를 받는다.
    - 판정이 실패하거나 시간 초과하면 장애 허용 규칙에 따라 후보 전체를 필터 없이 주입하고 보강 검색은 건너뛴다.
  - 상태 파일에는 실제로 주입된 키만 기록한다.
  - `augment`가 참이고 `config.json`에 `"forkWorkers": true`가 설정된 경우에만 보강 검색 워커를 시작한다.
    - 상태 파일 옆에 작업 파일(`mem4j-augment-job-*.json`)을 생성한다.
    - 숨김 서브커맨드 `mem4j hook claude-augment-worker <작업 파일>`을 분리된 프로세스로 시작하고 즉시 반환한다.
    - Windows에서는 `CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP`으로, 그 외 OS에서는 `Setsid`로 실행한다.
      - `DETACHED_PROCESS`는 콘솔이 없어 자식 콘솔 프로세스마다 콘솔 창이 화면에 열리므로 사용하지 않는다.
    - 표준 입출력은 연결하지 않으며 로그는 세션별 로그 파일에 기록한다.
  - 보강 검색 워커는 시작할 때 작업 파일을 삭제하고 `haiku` 모델로 독립 호출(타임아웃 90초)한다.
    - 메인 세션 트랜스크립트에서 최근 3턴을 읽어 입력으로 사용한다.
    - 프롬프트 분류 기준은 로컬 세션 뷰어와 공유한다.
    - 마지막 턴이 현재 프롬프트와 일치하면 그 턴을 제외하고 직전 3턴을 취한다.
    - 트랜스크립트 경로가 비어 있거나 추출된 턴이 없으면 호출 없이 `skipped`(`no_transcript_turns`)로 종료한다.
    - 호출 옵션은 판정 호출과 같으며 `--json-schema`(`{"query": string}`)를 적용한다.
    - 입력은 최근 턴과 현재 프롬프트를 태그로 감싸 표준 입력으로 전달한다.
    - 반환 질의가 비어 있거나 줄바꿈이 있거나 300자를 넘으면 회상을 건너뛴다.
      - 이때 `augmentedQuery`는 로그에 남기고 `skipped`(`invalid_augment_query`)로 기록한다.
    - 보강 검색 질의로 회상한 뒤 이미 주입된 키를 제외하고, 새 `Statement`·`Event` 후보를 판정 모델로 다시 선별한다(`augment` 필드는 무시한다).
    - 남는 항목이 있으면 상태 파일 옆 `mem4j-async-recall.json`에 임시 파일 작성 뒤 이름 바꾸기로 저장한다.
  - `claude-post-tool-use`는 식별자 기록 뒤에 `mem4j-async-recall.json`을 읽으며, 저장소나 네트워크에는 접근하지 않는다.
    - 파일의 턴 번호가 현재 턴과 다르면 삭제하고 아무것도 출력하지 않는다.
    - 턴 번호가 일치하면 상태 잠금 하에 중복 주입 필터를 적용한 뒤 파일을 삭제하고 `PostToolUse` `additionalContext`로 주입한다.
    - 잠금 획득에 실패하면 잠금 없이 읽은 상태로 필터링해 출력한다.
  - `claude-user-prompt`는 새 턴을 시작할 때 이전 턴에서 남은 `mem4j-async-recall.json`을 삭제한다.
  - 추후 실사용 분석을 위해 세션별 로그에 턴 번호, 호출별 모델 별칭, 판정과 워커 실행 내역을 기록한다.
    - `claude-user-prompt`: `turn`, `judgeCandidates`, `judgeKept`, `judgeDropped`, `augment`, `workerStarted`, `judgeMs`, `judgeModel`, `judgeTokens`, `judgeCostUsd`
    - `claude-augment-worker`: `turn`, `augmentedQuery`, `judgeCandidates`, `judgeKept`, `judgeDropped`, `resultWritten`, `augmentMs`, `augmentModel`, `augmentTokens`, `augmentCostUsd`, `recallMs`, `judgeMs`, `judgeModel`, `judgeTokens`, `judgeCostUsd`
- `config.json` 비활성화 스위치
  - `memory`(기본값 참): 거짓이면 Claude Code와 `agy`의 모든 훅과 숨김 워커가 빈 응답과 `memory_disabled` 로그만 남기고 즉시 종료한다.
  - `forkWorkers`(기본값 거짓): 참일 때에만 보강 검색 워커와 갈무리 워커를 실행한다.
  - `forkWorkers`가 거짓이어도 회상·주입·판정 필터링·`augment` 로그, `claude-stop` 턴 기록, `claude-session-end` 종료 표시는 유지한다.
- Claude Code 갈무리 워커
  - `claude-stop`은 턴 기록만 저장하고, `claude-pre-compact`와 `claude-session-end`는 턴을 기록하지 않고 갈무리 워커를 시작한다.
  - 메인 모델 계열이 `opus` 또는 `fable`일 때에만 작업 파일(`mem4j-gather-job-<트리거>-*.json`)을 생성한다.
    - 메인 모델 ID는 트랜스크립트의 마지막 비-사이드체인 `assistant` 항목에서 우선 읽고, 없으면 상태 파일의 `model`로 폴백한다.
    - 갈무리 워커의 `claude -p` 분기 호출에는 버전이 붙은 ID 대신 계열 별칭(`opus` 또는 `fable`)을 넘긴다.
    - 숨김 서브커맨드 `mem4j hook claude-distill-worker <작업 파일>`을 분리된 프로세스로 시작하고 즉시 반환한다.
    - `SessionEnd` 훅은 실행 예산이 1.5초이므로 작업 파일 생성과 프로세스 시작만 수행하고 반환한다.
  - `SessionEnd` 갈무리 워커는 운영체제 잠금(`mem4j-gather.lock`)으로 세션당 하나만 실행한다.
    - Windows에서는 `LockFileEx`, 그 외 OS에서는 `flock`을 사용한다.
    - `PreCompact`는 잠금을 건너뛰고 병렬로 실행한다.
    - 워커는 실행 동안 잠금 파일 핸들을 열어 두고, 종료하면 운영체제가 잠금을 해제한다.
    - 잠금 획득에 실패한 `SessionEnd` 워커는 `mem4j-gather.rerun` 표시를 남기고 종료한다.
    - 워커는 패스를 마칠 때마다 재실행 예약 표시를 소비하고, 잠금 해제 직후에도 표시를 한 번 더 확인해 경합을 피한다.
  - 상태 파일의 `lastGatheredTurn`보다 큰 턴만 턴 기록 파일에서 읽어 처리하며, 같은 턴 번호는 마지막 줄을 사용한다.
    - 성공 뒤에는 처리한 가장 높은 턴 번호로 `lastGatheredTurn`을 올리되, 병렬 `PreCompact` 실행을 고려해 값을 낮추지는 않는다.
  - 분기 실행에는 별도 타임아웃을 두지 않으며 `--tools "Bash"`, `--allowedTools "Bash(mem4j *)"` 옵션을 적용한다.
    - 권한과 출력은 `--permission-mode dontAsk`와 `--output-format json`으로 지정하며 `--json-schema`는 사용하지 않는다.
    - 보고는 최종 응답 텍스트의 JSON 객체로 받으며, `changes`, `instructionProposals`, `usage` 세 필드로 구성한다.
    - `instructionProposals`는 `scopes`·`title`·`body`·`reason`을, `usage`는 `turn`·`usedKeys`를 포함한다.
    - `mem4j` 프로세스가 `changes`는 알림 파일에, `instructionProposals`는 `mem4j-pending-instructions.jsonl`에 쓴다.
    - 처리한 턴마다 `"kind": "gather"` 턴 기록을 덧붙이되, `usedKeys`는 턴별로 적고 `changes`는 해당 패스의 가장 높은 턴 기록에만 한 번 적는다.
  - `claude-session-end`는 상태 파일의 `sessionEnded`를 참으로 설정하고, `claude-session-start`는 거짓으로 초기화한다.
    - `sessionEnded`가 참인 상태로 완료된 워커는 알림 파일과 보류 파일 기록을 건너뛰고 턴 기록만 남긴다.
  - `claude-user-prompt`는 알림 파일과 같은 방식으로 보류 파일을 소비해 알림 블록에 함께 넣으며, 짧은 프롬프트에서도 전달한다.
  - 세션별 로그에 갈무리 실행 내역을 기록한다.
    - `claude-stop`: `turn`
    - `claude-pre-compact`, `claude-session-end`: `turn`, `workerStarted`
    - `claude-distill-worker`: `turn`, `trigger`, `queued`, `turnRange`, `changeCount`, `proposalCount`, `distillMs`, `distillModel`, `distillTokens`
    - `claude-distill-rerun`: `turn`, `status`(`set` 또는 `consumed`), `trigger`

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
  - `--json-schema`도 도구 목록을 바꿔 캐시를 무효화하므로 분기 워커에서는 사용하지 않는다.
- 분기 세션에서도 메인 세션과 같은 훅이 실행된다.
- `claude -p --output-format json`의 토큰과 비용 필드는 분기 여부에 따라 범위가 다르다.
  - 분기 호출의 `total_cost_usd`와 `modelUsage`에는 원본 세션의 누적 사용량이 포함된다.
  - 최상위 `usage` 객체의 토큰 필드만 이번 실행의 전체 API 호출 합계다.
    - `input_tokens`, `cache_read_input_tokens`, `output_tokens`와 `cache_creation` 아래 `ephemeral_5m_input_tokens`·`ephemeral_1h_input_tokens`를 읽는다.
    - 로그의 토큰 객체에는 캐시 쓰기를 `cacheCreation5m`과 `cacheCreation1h`로 나누어 기록하며, 구분 값이 없으면 `cache_creation_input_tokens`를 `cacheCreation1h`로 기록한다.
  - `usage.iterations`는 마지막 API 호출만 포함하므로 사용하지 않는다.
  - 비분기 호출(판정 모델)의 `total_cost_usd`는 해당 호출의 단독 비용이다.
  - 분기 호출 로그에는 누적 비용을 빼고 최상위 `usage` 토큰만 기록하며, 비분기 호출에는 토큰과 `total_cost_usd`를 함께 기록한다.

## 로컬 세션 뷰어(`mem4j view`)

- `mem4j view [-session <세션 ID>]`는 `127.0.0.1`의 빈 포트에 로컬 HTTP 서버를 열고 URL을 출력한다.
  - 종료 신호를 받을 때까지 실행되며 Claude Code 세션만 지원한다.
- `-session`을 생략하면 현재 작업 디렉터리를 `~/.claude/projects/` 규칙(비영숫자를 `-`로 치환)으로 인코딩해 수정 시각이 가장 최근인 `*.jsonl`을 고른다.
  - 해당 폴더가 없으면 상위 디렉터리로 올라가며 찾는다.
  - 실행 중 같은 프로젝트 폴더에 새 세션이 생기면 보던 세션을 유지하고 화면 상단에 안내를 표시한다.
- 서버는 트랜스크립트와 `~/.config/mem4j/logs/<세션 ID>.jsonl`의 크기를 1초마다 확인해 새로 추가된 줄만 읽어 SSE(`/events`)로 브라우저에 보낸다.
  - 메인 세션 응답은 `message.id` 기준으로 중복을 제거해 한 번만 집계한다.
  - 로그의 턴 번호는 트랜스크립트의 사용자 프롬프트, 다른 세션에서 온 메시지(`<cross-session-message>`), 큐 주입(`queue-operation` `remove`) 순번에 대응시킨다.
    - 요청 중단 표시(`[Request interrupted by user`로 시작하는 메시지)는 프롬프트로 세지 않는다.
- 화면은 세션 헤더, 카테고리별 집계 표(`main`, `judge`, `augment`, `distill`, 합계), 백그라운드 대 메인 비용 비율, 프롬프트별 타임라인으로 구성한다.
  - 타임라인은 최근 20개 프롬프트를 기본으로 보여 주고, 이전 프롬프트는 버튼으로 펼친다.
  - 턴마다 `main` 행은 토큰과 비용을 합쳐 한 행으로 만들고 해당 턴의 맨 위에 배치한다.
    - 비용을 계산하지 못한 응답이 하나라도 포함되면 합친 행에는 비용을 표시하지 않는다.
  - 주입 키와 중복 키가 모두 없는 `ok`나 `skipped` 상태의 `PostToolUse` 훅 행은 표시하지 않는다.
    - 표시되는 `PostToolUse` 훅 행에는 로그의 `toolName`이 있으면 도구 이름을 함께 적는다.
  - 상태가 `ok`나 `skipped`인 `Stop` 훅 행도 표시하지 않는다.
  - 같은 메시지가 연속되는 `PostToolUse` 항목은 하나로 묶어 횟수와 평균 소요 시간을 표시한다.
  - 주입(`inject`) 행의 버튼으로 mem4j가 메인 세션에 실제로 주입한 본문을 펼쳐 볼 수 있다.
    - 본문은 처음 펼칠 때 `/api/inject/<ID>`로 불러온다.
    - `SessionStart`와 `PostToolUse`는 mem4j `hook_success` 첨부의 `stdout` JSON에서 본문을 읽는다.
    - `UserPromptSubmit`은 `hook_additional_context` 첨부에서 읽는다.
      - 같은 턴에 `skipped`가 아닌 `claude-user-prompt` 로그가 있을 때만 표시한다.
  - `PostToolUse` 주입 행은 `async`로 표시하고, 타임라인 행의 비용은 해당 행 배지와 같은 글자색으로 표시한다.
  - 판정 행에는 판정 모델이 버린 키와 중복으로 제외한 키를 함께 표시하며, 판정 없이 중복 키만 있으면 훅 행에 표시한다.
- 비용은 모델별 API 단가표로 추산하며, `judge`는 `judgeCostUsd`를, 신규 `claude-augment-worker`는 `augmentCostUsd`를 그대로 사용한다.
  - 신규 `claude-augment-worker` 행은 `augment` 배지로 표시한다.
  - 과거 `claude-rewrite-worker` 로그와 `rewrite*` 필드도 `augment` 카테고리로 계속 읽는다.
    - 이 과거 행에는 `fork` 배지와 100K 초과 `haiku` 단가 추산을 유지한다.
  - 과거 로그의 `cacheCreation` 단일 필드는 1시간 단가로 계산한다.
  - 단가표에 없는 모델은 토큰 수만 표시하고 비용은 출력하지 않는다.

## 훅 스모크 테스트

- `mem4j hook` 각 서브커맨드에 샘플 stdin JSON을 파이프로 넘겨 출력 JSON 형식을 확인한다.
  - 짧은 입력(`"응"`, `"ping"`)에서 임베딩 호출 없이 빈 응답이 나오는지 확인한다.
  - `agy-pre-invocation`에 같은 `conversationId`와 `lastUserInput`을 두 번 연속 넘겨 두 번째 호출이 건너뛰어지는지 확인한다.
- 실제 Claude Code와 `agy` 세션에서 `SessionStart` 주입 내용이 프롬프트 인젝션 경고 없이 정상 수용되는지 확인한다.
