import io
import json
import re
import shutil
import subprocess
from collections.abc import Callable
from pathlib import Path

import anti_claudeism
import pytest


def write_transcript(tmp_path: Path, records: list[dict[str, object]]) -> Path:
    path = tmp_path / "transcript.jsonl"
    path.write_text("\n".join(json.dumps(record) for record in records) + "\n", encoding="utf-8")
    return path


def user_input(text: str = "고쳐줘") -> dict[str, object]:
    return {"type": "user", "message": {"role": "user", "content": text}}


def tool_use(name: str, args: dict[str, object]) -> dict[str, object]:
    block = {"type": "tool_use", "name": name, "input": args}
    return {"type": "assistant", "message": {"role": "assistant", "content": [block]}}


def edit(path: str) -> dict[str, object]:
    return tool_use("Edit", {"file_path": path, "old_string": "a", "new_string": "b"})


def write_dictionary(path: Path, items: list[dict[str, str]]) -> Path:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(items, ensure_ascii=False), encoding="utf-8")
    return path


CONSUMER = {"term": "소비자", "as": "컴퓨터 용어에서 consumer의 직역", "use": "컨슈머"}


def test_edited_files_starts_over_at_each_user_input(tmp_path: Path) -> None:
    transcript = write_transcript(
        tmp_path,
        [user_input(), edit("/repo/before.md"), user_input(), edit("/repo/after.md")],
    )
    assert anti_claudeism.edited_files(transcript) == [Path("/repo/after.md")]


def test_edited_files_keeps_going_past_injected_and_sidechain_records(tmp_path: Path) -> None:
    injected: dict[str, object] = {
        "type": "user",
        "isMeta": True,
        "message": {"content": [{"type": "text", "text": "스킬 본문"}]},
    }
    subagent_prompt: dict[str, object] = {"type": "user", "isSidechain": True, "message": {"content": "조사해줘"}}
    transcript = write_transcript(
        tmp_path,
        [user_input(), edit("/repo/a.md"), injected, subagent_prompt, edit("/repo/b.md")],
    )
    assert anti_claudeism.edited_files(transcript) == [Path("/repo/a.md"), Path("/repo/b.md")]


def test_edited_files_drops_what_an_interrupted_turn_wrote(tmp_path: Path) -> None:
    interrupted: dict[str, object] = {
        "type": "user",
        "message": {"content": [{"type": "text", "text": "[Request interrupted by user]"}]},
    }
    transcript = write_transcript(tmp_path, [user_input(), edit("/repo/half-written.md"), interrupted])
    assert anti_claudeism.edited_files(transcript) == []


def test_edited_files_takes_only_edit_tools_and_dedupes(tmp_path: Path) -> None:
    transcript = write_transcript(
        tmp_path,
        [
            user_input(),
            tool_use("Bash", {"command": "sed -i s/a/b/ /repo/shell.md"}),
            edit("/repo/a.md"),
            tool_use("NotebookEdit", {"notebook_path": "/repo/nb.ipynb", "new_source": "x"}),
            edit("/repo/a.md"),
        ],
    )
    assert anti_claudeism.edited_files(transcript) == [Path("/repo/a.md"), Path("/repo/nb.ipynb")]


def test_edited_files_survives_a_broken_line(tmp_path: Path) -> None:
    transcript = tmp_path / "transcript.jsonl"
    transcript.write_text(
        json.dumps(user_input()) + "\n{ this is not json\n" + json.dumps(edit("/repo/a.md")) + "\n",
        encoding="utf-8",
    )
    assert anti_claudeism.edited_files(transcript) == [Path("/repo/a.md")]


def test_edited_files_returns_empty_when_transcript_is_gone(tmp_path: Path) -> None:
    assert anti_claudeism.edited_files(tmp_path / "nowhere.jsonl") == []


def test_later_dictionary_wins_the_same_term(tmp_path: Path) -> None:
    first = write_dictionary(tmp_path / "first.json", [CONSUMER])
    second = write_dictionary(tmp_path / "second.json", [{"term": "소비자", "as": "다시 정한 것", "use": ""}])
    entries, _, _ = anti_claudeism.load_dictionary([first, second])
    assert [(entry.term, entry.judged_as, entry.use) for entry in entries] == [("소비자", "다시 정한 것", "")]


def test_missing_dictionary_is_skipped(tmp_path: Path) -> None:
    first = write_dictionary(tmp_path / "first.json", [CONSUMER])
    entries, _, _ = anti_claudeism.load_dictionary([first, tmp_path / "nowhere.json"])
    assert [entry.term for entry in entries] == ["소비자"]


def test_dictionary_saved_as_cp949_is_read(tmp_path: Path) -> None:
    path = tmp_path / "cp949.json"
    path.write_bytes(json.dumps([CONSUMER], ensure_ascii=False).encode("cp949"))
    entries, _, _ = anti_claudeism.load_dictionary([path])
    assert [entry.judged_as for entry in entries] == ["컴퓨터 용어에서 consumer의 직역"]


def test_broken_dictionary_is_skipped(tmp_path: Path) -> None:
    broken = tmp_path / "broken.json"
    broken.write_text("[{ not json", encoding="utf-8")
    good = write_dictionary(tmp_path / "d.json", [CONSUMER])
    entries, _, _ = anti_claudeism.load_dictionary([broken, good])
    assert [entry.term for entry in entries] == ["소비자"]


def test_dictionary_that_is_not_an_array_is_skipped_with_a_warning(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    wrong = tmp_path / "wrong.json"
    wrong.write_text(json.dumps({"entries": [CONSUMER]}, ensure_ascii=False), encoding="utf-8")
    entries, _, _ = anti_claudeism.load_dictionary([wrong])
    assert entries == []
    assert "배열이 아니다" in capsys.readouterr().err


def test_uncompilable_term_is_skipped(tmp_path: Path) -> None:
    path = write_dictionary(tmp_path / "d.json", [{"term": "(", "as": "깨진 정규식", "use": ""}, CONSUMER])
    entries, _, _ = anti_claudeism.load_dictionary([path])
    assert [entry.term for entry in entries] == ["소비자"]


def test_ok_entry_is_kept_out_of_detection(tmp_path: Path) -> None:
    path = write_dictionary(tmp_path / "d.json", [CONSUMER, {"term": "소비", "as": "ok", "use": ""}])
    entries, ok, _ = anti_claudeism.load_dictionary([path])
    assert [entry.term for entry in entries] == ["소비자"]
    assert [pattern.pattern for pattern in ok] == ["소비"]


def test_ok_entry_filters_a_match_by_the_detected_string(tmp_path: Path) -> None:
    target = tmp_path / "doc.md"
    target.write_text("축이라는 기준\n건축이 무너진다\n", encoding="utf-8")
    path = write_dictionary(
        tmp_path / "d.json",
        [{"term": "(?<![가-힣])축이", "as": "axis의 직역", "use": ""}, {"term": "축", "as": "ok", "use": ""}],
    )
    entries, ok, _ = anti_claudeism.load_dictionary([path])
    assert anti_claudeism.scan(target, entries, ok) == []
    assert [finding.line for finding in anti_claudeism.scan(target, entries, [])] == [1]


def test_scan_reports_every_position_in_order(tmp_path: Path) -> None:
    target = tmp_path / "doc.md"
    target.write_text("첫 줄\n소비자가 온다\n\n소비자 큐\n", encoding="utf-8")
    entries, ok, _ = anti_claudeism.load_dictionary([write_dictionary(tmp_path / "d.json", [CONSUMER])])
    assert [(finding.line, finding.matched) for finding in anti_claudeism.scan(target, entries, ok)] == [
        (2, "소비자"),
        (4, "소비자"),
    ]


def test_scan_reads_cp949(tmp_path: Path) -> None:
    target = tmp_path / "doc.md"
    target.write_bytes("소비자 큐\n".encode("cp949"))
    entries, ok, _ = anti_claudeism.load_dictionary([write_dictionary(tmp_path / "d.json", [CONSUMER])])
    assert [finding.matched for finding in anti_claudeism.scan(target, entries, ok)] == ["소비자"]


def test_scan_skips_a_file_that_is_not_text(tmp_path: Path) -> None:
    target = tmp_path / "blob.bin"
    target.write_bytes(b"\xff\xfe\x00\x80\x81\x82")
    entries, ok, _ = anti_claudeism.load_dictionary([write_dictionary(tmp_path / "d.json", [CONSUMER])])
    assert anti_claudeism.scan(target, entries, ok) == []


def test_scan_skips_a_file_over_the_size_cap(tmp_path: Path) -> None:
    target = tmp_path / "big.md"
    target.write_text("소비자\n" + "가" * anti_claudeism.MAX_FILE_BYTES, encoding="utf-8")
    entries, ok, _ = anti_claudeism.load_dictionary([write_dictionary(tmp_path / "d.json", [CONSUMER])])
    assert anti_claudeism.scan(target, entries, ok) == []


def test_scan_skips_a_file_that_is_gone(tmp_path: Path) -> None:
    entries, ok, _ = anti_claudeism.load_dictionary([write_dictionary(tmp_path / "d.json", [CONSUMER])])
    assert anti_claudeism.scan(tmp_path / "nowhere.md", entries, ok) == []


def scan_lines(tmp_path: Path, name: str, text: str) -> list[int]:
    target = tmp_path / name
    target.write_bytes(text.encode("utf-8"))
    entries, ok, _ = anti_claudeism.load_dictionary([write_dictionary(tmp_path / "d.json", [CONSUMER])])
    return [finding.line for finding in anti_claudeism.scan(target, entries, ok)]


@pytest.mark.parametrize("name", ["doc.md", "doc.mdx", "doc.markdown", "DOC.MD"])
def test_scan_skips_quoted_lines_in_markdown(tmp_path: Path, name: str) -> None:
    assert scan_lines(tmp_path, name, "> 소비자 큐\n   >소비자\n소비자 큐\n") == [3]


def test_scan_skips_quotes_nested_in_a_list_but_not_the_bullets_under_them(tmp_path: Path) -> None:
    text = "- 예시\n  - > 소비자가 온다\n    > 소비자 큐로\n    - 소비자는 직역이다\n1. > 소비자\n"
    assert scan_lines(tmp_path, "doc.md", text) == [4]


def test_scan_skips_mentions_closed_on_the_same_line_in_markdown(tmp_path: Path) -> None:
    assert scan_lines(tmp_path, "doc.md", "⁌소비자⁍ 큐\n소비자 ⁌소비자\n⁍ ⁌⁍\n") == [2, 2]


def test_scan_keeps_quotes_and_mentions_outside_markdown(tmp_path: Path) -> None:
    assert scan_lines(tmp_path, "doc.py", "> 소비자 큐\n⁌소비자⁍\n") == [1, 2]


def test_scan_keeps_alert_blocks_but_not_the_quote_after_them(tmp_path: Path) -> None:
    text = "> [!note]\n> 소비자 큐\n>\n> 소비자\n\n> 소비자\n- > [!WARNING]\n  > 소비자\n- > 소비자\n"
    assert scan_lines(tmp_path, "doc.md", text) == [2, 4, 8]


ROOT = Path("/repo").resolve()
DOC = ROOT / "docs" / "queue.md"


def finding_of(term: str, judged_as: str, use: str, matched: str) -> anti_claudeism.Finding:
    entry = anti_claudeism.Entry(term, judged_as, use, re.compile(term))
    return anti_claudeism.Finding(DOC, 12, matched, entry)


def test_describe_matches_the_designed_wording() -> None:
    finding = finding_of("소비자", "컴퓨터 용어에서 consumer의 직역", "컨슈머", "소비자")
    assert anti_claudeism.describe(finding, ROOT) == (
        'docs/queue.md:12  "소비자"가 컴퓨터 용어에서 consumer의 직역으로 쓰였다면 "컨슈머"로 수정한다.'
    )


def test_describe_drops_the_replacement_when_use_is_empty() -> None:
    finding = finding_of("재수출", "re-export의 직역", "", "재수출")
    assert (
        anti_claudeism.describe(finding, ROOT)
        == 'docs/queue.md:12  "재수출"이 re-export의 직역으로 쓰였다면 수정한다.'
    )


def test_describe_picks_the_josa_from_the_detected_string() -> None:
    finding = finding_of("되어지", "이중 피동", "", "되어졌")
    assert '"되어졌"이 이중 피동으로 쓰였다면 수정한다.' in anti_claudeism.describe(finding, ROOT)


@pytest.mark.parametrize(
    ("judged_as", "expected"),
    [("파이프라인의 축", "축으로"), ("표준어", "표준어로"), ("직렬", "직렬로"), ("queue", "queue로")],
)
def test_describe_puts_euro_only_after_a_closed_syllable(judged_as: str, expected: str) -> None:
    finding = finding_of("소비자", judged_as, "", "소비자")
    assert f"{expected} 쓰였다면" in anti_claudeism.describe(finding, ROOT)


def test_describe_picks_the_josa_after_the_replacement_too() -> None:
    finding = finding_of("소비자", "consumer의 직역", "출력", "소비자")
    assert anti_claudeism.describe(finding, ROOT).endswith('쓰였다면 "출력"으로 수정한다.')


def test_describe_falls_back_to_the_absolute_path_outside_the_project() -> None:
    finding = finding_of("소비자", "consumer의 직역", "", "소비자")
    assert anti_claudeism.describe(finding, Path("/elsewhere").resolve()).startswith(f"{DOC}:12")


def test_describe_falls_back_to_the_absolute_path_without_a_project_root() -> None:
    finding = finding_of("소비자", "consumer의 직역", "", "소비자")
    assert anti_claudeism.describe(finding, None).startswith(f"{DOC}:12")


SHIPPED = Path(anti_claudeism.__file__).with_name(anti_claudeism.DICTIONARY_NAME)


def scan_text(tmp_path: Path, text: str) -> list[str]:
    target = tmp_path / "doc.md"
    target.write_text(text, encoding="utf-8")
    entries, ok, _ = anti_claudeism.load_dictionary([SHIPPED])
    return [finding.matched for finding in anti_claudeism.scan(target, entries, ok)]


@pytest.mark.parametrize(
    ("text", "matched"),
    [
        ("소비자 큐를 만든다", "소비자"),
        ("배압이 걸린다", "배압"),
        ("모듈을 재수출한다", "재수출"),
        ("축이라는 기준", "축이"),
        ("Cloud Run 축은 잡 성공이 곧 롤아웃이다", "축은"),
        ("두 축 모두 헬스체크가 같다", "축"),
        ("그렇게 되어졌다", "되어졌"),
        ("그렇게 되어진다", "되어진"),
        ("되어지다", "되어지"),
        ("실패 경로를 덮는 테스트", "덮는"),
        ("경계 조건을 덮지 못한다", "덮지"),
        ("형제까지 덮도록 확장자로 건다", "덮도"),
        ("한 항목이 여럿을 덮은 채로 남는다", "덮은"),
        ("이 앱은 Cloud Run에 산다", "산다"),
        ("Cloud Run에 사는 앱", "사는"),
        ("이슈 링크는 MR 본문이 진다", "진다"),
        ("아무것도 끌고 오지 않는다", "끌고 오"),
        ("의존성을 끌고 온다", "끌고 온"),
        ("그 위에 세운 가정", "세운"),
        ("주어를 잘못 세웠다", "세웠"),
        ("가정을 세우고 검증한다", "세우"),
        ("훅의 입출력 계약을 조사했다", "계약"),
        ("설계가 딛고 선 사실", "딛고"),
        ("판단이 딛는 기준", "딛는"),
        ("둘을 가르는 것은 갱신 주체다", "가르는"),
        ("무엇을 볼지 먼저 가른다", "가른다"),
        ("스테이지가 늘면 테이블만 갈린다", "갈린다"),
        ("둘로 갈라 쓴다", "갈라"),
        ("그 제약이 우리를 묶는다", "묶는"),
        ("적재 측 비용은 낮다", "측"),
        ("성능 부분을 개선한다", "부분"),
        ("ingester에는 닿지 않는다", "닿지"),
        ("상한이 듣는지 재는 수단", "재는"),
        ("경로별로 무엇이 좁히나", "이 좁히"),
        ("아무것도 막지 않는 라벨", "막지"),
        ("push를 막아 PR을 거치게 한다", "막아"),
        ("쿠키는 host-only로 굽는다", "굽는"),
        ("검증에 구멍이 생긴다", "구멍"),
        ("폴백을 두면 방어선이 무너진다", "방어선"),
        ("새는 방향으로 잘못 판정한다", "새는"),
        ("게이트가 검증 없이 열린다", "게이트"),
        ("사람이 개입하는 관문이다", "관문"),
        ("쿼리 하나가 떨어져 나간다", "떨어져 나"),
        ("프루닝이 걸렸는지는 이 지표가 답한다", "답한"),
        ("값에 stage를 함께 싣는다", "싣는"),
        ("한 문자열에 나란히 실어 보낸다", "실어"),
        ("조회가 이 둘에 어떻게 기대는지", "기대는"),
        ("이 설정을 타는 스크립트", "타는"),
        ("설정을 타지 않고 직접 접속한다", "타지"),
        ("필요해지면 그때 얹으면 된다", "얹으"),
        ("이 MR이 닫는 간극은 다음과 같다", "닫는"),
        ("점수 0을 낸다", "낸다"),
        ("판정 결과를 내어 준다", "내어"),
        ("문장이 성립하는지 본다", "본다"),
        ("중복으로 본다", "본다"),
        ("당첨 포즈의 방향", "당첨"),
        ("콘솔 홍수를 억제한다", "홍수"),
        ("학습한 은행에서 자세를 고른다", "은행"),
        ("값싸게 판정한다", "값싸"),
        ("값싼 발동 판정", "값싼"),
        ("가림에 강인하다", "강인"),
        ("조용히 무시한다", "조용히"),
        ("예외를 삼키고 넘어간다", "삼키"),
        ("로그를 한 번에 떨군다", "떨군"),
        ("중복을 남기는 쪽으로 보수적이다", "보수적"),
        ("서버 기동 메시지", "기동"),
        ("그리기를 건너뛰는 자리끼움", "자리끼움"),
        ("본로직은 좌상단을 구한다", "본로직"),
        ("앵커만큼 되뺀 좌상단", "되뺀"),
        ("남길 진단거리가 없다", "진단거리"),
        ("log_level을 바닥으로 내린다", "바닥"),
        ("서브픽셀 밀림을 흡수한다", "밀림"),
        ("아는 칸만 채점하므로", "채점"),
        ("진행 방향을 상태로 들고 다닌다", "들고"),
        ("자세와 인식 임계만 든다", "든다"),
        ("실패 사례를 남겨 둔다", "둔다"),
        ("이 자리를 그대로 두어야 한다", "두어"),
        ("전제가 선다", "선다"),
        ("이 분리가 서는지 확인한다", "서는"),
        ("계획이 서면 그대로 실행한다", "서면"),
        ("'안 잡힘=없음'이 서지 않는다", "서지"),
        ("사전을 통째로 교체한다", "통째"),
        ("데이터셋을 훑는다", "훑"),
        ("맨 아래 행부터 위로 훑어 올라간다", "훑"),
        ("무엇이 바뀌었는지 되짚는다", "되짚"),
        ("학습으로 떨어지지 않는다", "떨어지"),
        ("검출 하한 아래로 떨어졌다", "떨어졌"),
        ("하한 아래로 떨어진 프레임", "떨어진"),
        ("임계가 0.45 이상에 놓인다", "놓인"),
        ("이 세션을 낳은 설정값", "낳은"),
        ("캐릭터는 발밑에 앉으므로", "앉으"),
        ("변이별 값이 이김", "이김"),
        ("배경 칸을 떨어뜨린다", "떨어뜨"),
        ("흔적 하한이 배경까지 주워 담는다", "주워 담"),
        ("캐릭터를 허공으로 보냈다", "허공"),
        ("격자로 박는다", "박는"),
        ("보정 기준 화면으로 굳어 있다", "굳어"),
        ("유지 시간을 2초로 되민다", "되민"),
        ("엉뚱한 화면에서 켰다", "엉뚱"),
        ("되레 출력이 늘어난다", "되레"),
        ("원본도 하나 곁들여 담는다", "곁들"),
        ("(C, 1, 1)로 편다", "편다"),
        ("변이별 값이 앞선다", "앞선다"),
        ("루프를 돈다", "돈다"),
        ("리뷰 라운드를 도는 중이다", "도는"),
        ("스냅샷을 뜨고 버퍼를 비운다", "스냅샷을 뜨"),
        ("한쪽을 찍어 보내지 않는다", "찍어 보내"),
        ("배경 칸이 top-1을 가져가지 못한다", "가져가"),
        ("탭이 늦게 먹어 매칭이 어긋난다", "먹어"),
        ("배경이 통과하지 않게 조인다", "조인다"),
        ("임계를 더 조이지 않는다", "조이지"),
        ("성한 칸은 0.01 이하다", "성한"),
        ("갈음할 표현은 그 문장에서 찾는다", "갈음"),
        ("문장을 계사로 끝냈다", "계사"),
        ("앞 문장의 서술어를 되받아 주어로 쓴다", "되받"),
        ("한쪽으로 몰리는 식의 맞바꿈이 잦다", "는 식의"),
        ("이 모듈은 칸이 가려져 있다고 말한다", "말한다"),
        ("coarse를 흔들어 교정을 유도한다", "흔들어"),
        ("coarse를 흔든 뒤 다시 잰다", "흔든"),
        ("control을 거꾸로 import하지 않게", "거꾸로"),
        ("곧장 판정에 들어간다", "곧장"),
        ("오탐을 거른다", "거른"),
        ("잡음을 거르는 단계", "거르"),
        ("- 그 표현이 가장 짧다", "그 표현이"),
        ("판정을 적는다. 그 판정은 근거가 된다", "그 판정은"),
        ("호환성을 깨뜨린 변경", "깨뜨린"),
        ("기존 호출을 깨뜨리지 않는다", "깨뜨리"),
        ("찌꺼기를 치우는 로직", "치우"),
        ("임시 파일을 치운다", "치운"),
        ("남은 설정을 치워야 한다", "치워"),
    ],
)
def test_shipped_dictionary_catches_what_it_is_registered_for(tmp_path: Path, text: str, matched: str) -> None:
    assert scan_text(tmp_path, text) == [matched]


@pytest.mark.parametrize(
    "text",
    [
        "건축이 무너진다",
        "압축이 풀린다",
        "축소된 결과를 확인한다",
        "축적된 데이터가 많다",
        "그렇게 되어서 그렇다",
        "되어야 한다",
        "회사는 이렇게 한다",
        "조사는 끝났다",
        "응답이 느려진다",
        "테스트가 만들어진다",
        "눈이 뒤덮인 산",
        "기존 파일을 덮어쓰지 않는다",
        "병렬 세션이 덮어쓰므로 이름을 나눈다",
        "다음 주기의 검출이 이전 기록을 덮어쓴다",
        "이 테스트는 새 값이 옛 값을 덮어쓴 결과를 확인한다",
        "두 세션이 같은 파일을 덮어써서 한쪽 수정이 사라진다",
        "나중에 읽은 사전이 앞선 항목을 덮어쓸 수도 있다",
        "프로젝트 설정이 기본값을 덮어씀으로써 훅의 동작이 달라진다",
        "이 스크립트는 원본 사진에 라벨을 덮어씌운 이미지를 만든다",
        "데이터를 끌어온다",
        "아무것도 딸려 오지 않는다",
        "논거로 내세운 기준",
        "조건을 앞세운 질의",
        "조건을 앞세워 정렬한다",
        "첫발을 내딛고 나아간다",
        "이름이 헷갈린다",
        "무엇을 볼지 가르치는 문서",
        "짐을 묶어 옮긴다",
        "관측 결과를 확인한다",
        "서버 측면의 비용",
        "대부분은 그렇다",
        "일부분만 고친다",
        "이 함수는 두 집합이 부분집합 관계인지 판정한다",
        "정규식이 부분일치를 허용한다",
        '"부분"은 없어도 되는 군더더기다',
        "'부분'은 없어도 되는 군더더기다",
        "“부분”은 없어도 되는 군더더기다",
        "‘부분’은 없어도 되는 군더더기다",  # noqa: RUF001 — 곡선 작은따옴표가 제외되는지 보는 케이스라 그 문자여야 한다
        "사전은 `부분`을 군더더기로 등재했다",
        "두 면이 맞닿지 않는다",
        "존재는 확인했다",
        "현재는 그렇지 않다",
        "간격이 좁다",
        "폭이 좁아진다",
        "가로막는 벽이 없다",
        "앞을 가로막아 버틴다",
        "본문과 동떨어진 예시를 걷어낸다",
        "캐시를 끄면 성능이 떨어진다",
        "캐시를 끄면 성능을 떨어뜨린다",
        "전처리가 정확도를 떨어뜨린다",
        "소박한 구성으로 시작한다",
        "접힌 목록을 펼친다",
        "한편 캐시는 그대로 유지한다",
        "인덱스가 메모리를 먹는다",
        "이너 조인으로 두 표를 합친다",
        "함수가 값을 돌려준다",
        "흔들림 보정으로 떨림을 줄인다",
        "구성한 목록을 작성한다",
        "점수가 잠깐 흔들린 것을 이동으로 읽는다",
        "- 그 밖의 파일은 여기에 만들지 않는다",
        "앞 문장이 여기서 끝나지 않고\n그 뒤로 이어진다",
        "숨구멍이 트인다",
        "철새는 돌아온다",
        "API 게이트웨이를 만든다",
        "필요한 것을 만들고 정리한다",
        "대답하지 않는다",
        "응답하는 시간을 확인한다",
        "실행이 끝난다",
        "실측으로 확인했다",
        "구현을 베낀 기대값",
        "빠르기를 기대한다",
        "불타는 장작을 옮긴다",
        "애타는 마음이 있다",
        "닫지 않은 파일과 소켓",
        "여닫는 문을 고친다",
        "메시지를 보낸다",
        "이 절로 문서를 끝낸다",
        "차이를 드러내어 보여 준다",
        "코드를 살펴본다",
        "먼저 알아본다",
        "결과를 지켜본다",
        "유지보수적인 관점에서 고른다",
        "잠에서 깨어난다",
        "원인을 깨닫는다",
        "한글이 깨진다",
        "인코딩이 깨진 문자열",
        "한쪽으로 치우친 분포",
        "표본이 치우쳐 있다",
    ],
)
def test_shipped_dictionary_leaves_these_alone(tmp_path: Path, text: str) -> None:
    assert scan_text(tmp_path, text) == []


@pytest.fixture
def hook_env(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """설치본 사전과 프로젝트 루트를 tmp에 만든다. 홈 사전은 없다."""
    installed = tmp_path / "installed"
    write_dictionary(installed / anti_claudeism.DICTIONARY_NAME, [CONSUMER])
    project = tmp_path / "repo"
    (project / "docs").mkdir(parents=True)
    home = tmp_path / "home"
    home.mkdir()
    # 설치본 사전은 스크립트 옆에서 읽으므로, 스크립트가 tmp에 있는 것처럼 꾸민다.
    monkeypatch.setattr(anti_claudeism, "__file__", str(installed / "anti_claudeism.py"))
    monkeypatch.setenv("CLAUDE_PROJECT_DIR", str(project))
    monkeypatch.setattr(anti_claudeism.Path, "home", staticmethod(lambda: home))
    return project


def run_hook(payload: dict[str, object], monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]) -> str:
    monkeypatch.setattr("sys.stdin", io.StringIO(json.dumps(payload)))
    assert anti_claudeism.main([]) == 0
    return capsys.readouterr().out


def test_dictionary_paths_are_read_installed_home_project(hook_env: Path, tmp_path: Path) -> None:
    assert anti_claudeism.dictionary_paths(anti_claudeism.project_root()) == [
        tmp_path / "installed" / "claudeism-dictionary.json",
        tmp_path / "home" / ".claude" / "claudeism-dictionary.json",
        hook_env.resolve() / ".claude" / "claudeism-dictionary.json",
    ]


def test_main_reports_the_findings_as_additional_context(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    target = hook_env / "docs" / "queue.md"
    target.write_text("소비자 큐를 만든다\n", encoding="utf-8")
    transcript = write_transcript(tmp_path, [user_input(), edit(str(target))])

    out = run_hook({"transcript_path": str(transcript), "stop_hook_active": False}, monkeypatch, capsys)

    payload = json.loads(out)
    assert payload["hookSpecificOutput"]["hookEventName"] == "Stop"
    assert payload["hookSpecificOutput"]["additionalContext"] == (
        f'{anti_claudeism.PREAMBLE}\n\ndocs/queue.md:1  "소비자"가 컴퓨터 용어에서 consumer의 직역으로 쓰였다면 "컨슈머"로 수정한다.'
    )


def test_main_says_nothing_on_the_second_stop(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    target = hook_env / "docs" / "queue.md"
    target.write_text("소비자 큐를 만든다\n", encoding="utf-8")
    transcript = write_transcript(tmp_path, [user_input(), edit(str(target))])

    assert run_hook({"transcript_path": str(transcript), "stop_hook_active": True}, monkeypatch, capsys) == ""


def test_main_says_nothing_when_the_turn_edited_nothing(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    transcript = write_transcript(tmp_path, [user_input(), tool_use("Bash", {"command": "ls"})])

    assert run_hook({"transcript_path": str(transcript)}, monkeypatch, capsys) == ""


def test_main_does_not_judge_the_dictionary_itself(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    project_dictionary = write_dictionary(hook_env / ".claude" / anti_claudeism.DICTIONARY_NAME, [CONSUMER])
    transcript = write_transcript(tmp_path, [user_input(), edit(str(project_dictionary))])

    assert run_hook({"transcript_path": str(transcript)}, monkeypatch, capsys) == ""


def test_main_does_not_judge_a_dictionary_off_the_read_paths(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """배포용 사전의 원본은 이 리포의 부트스트랩 스킬 아래에 있고, 읽는 경로 셋 어디에도 없다. 이름으로 걸러야 한다."""
    template = hook_env / "plugins" / "project-skills-bootstrap" / "skills" / "bootstrap-anti-claudeism"
    source = write_dictionary(template / anti_claudeism.DICTIONARY_NAME, [CONSUMER])
    assert source not in anti_claudeism.dictionary_paths(anti_claudeism.project_root())
    transcript = write_transcript(tmp_path, [user_input(), edit(str(source))])

    assert run_hook({"transcript_path": str(transcript)}, monkeypatch, capsys) == ""


def test_main_does_not_judge_its_own_test_file(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """이 파일은 등재된 표현을 케이스로 담고 있어 줄마다 탐지된다. 이름으로 제외해야 한다."""
    target = hook_env / "tests" / anti_claudeism.SELF_TEST_NAME
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text('("소비자 큐를 만든다", "소비자"),\n', encoding="utf-8")
    transcript = write_transcript(tmp_path, [user_input(), edit(str(target))])

    assert run_hook({"transcript_path": str(transcript)}, monkeypatch, capsys) == ""


def test_main_still_judges_the_other_files_of_the_turn(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    dictionary = write_dictionary(hook_env / ".claude" / anti_claudeism.DICTIONARY_NAME, [CONSUMER])
    target = hook_env / "docs" / "queue.md"
    target.write_text("소비자 큐를 만든다\n", encoding="utf-8")
    transcript = write_transcript(tmp_path, [user_input(), edit(str(dictionary)), edit(str(target))])

    out = run_hook({"transcript_path": str(transcript)}, monkeypatch, capsys)

    assert json.loads(out)["hookSpecificOutput"]["additionalContext"] == (
        f'{anti_claudeism.PREAMBLE}\n\ndocs/queue.md:1  "소비자"가 컴퓨터 용어에서 consumer의 직역으로 쓰였다면 "컨슈머"로 수정한다.'
    )


def test_main_ends_the_hook_with_zero_even_when_it_breaks(
    hook_env: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr("sys.stdin", io.StringIO("{깨진 JSON"))

    assert anti_claudeism.main([]) == 0
    assert capsys.readouterr().out == ""


QUEUE_FINDING = '"소비자"가 컴퓨터 용어에서 consumer의 직역으로 쓰였다면 "컨슈머"로 수정한다.'


@pytest.fixture
def cli_env(hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """명령줄에서 실행하면 `CLAUDE_PROJECT_DIR`이 없다. 프로젝트 루트에서 실행한 것으로 꾸민다.

    tmp의 상위 디렉터리가 git 저장소일 수 있으므로, git이 저장소를 찾아 올라가는 상한을 tmp로 정한다.
    """
    monkeypatch.delenv("CLAUDE_PROJECT_DIR")
    monkeypatch.setenv("GIT_CEILING_DIRECTORIES", str(tmp_path))
    monkeypatch.chdir(hook_env)
    return hook_env


def run_cli(argv: list[str], capsys: pytest.CaptureFixture[str]) -> tuple[int, str]:
    code = anti_claudeism.main(argv)
    return code, capsys.readouterr().out


def finding_lines(out: str) -> list[str]:
    """출력이 머리말과 빈 줄로 시작하는지 확인하고, 그 뒤의 탐지 결과를 돌려준다."""
    preamble, blank, *lines = out.splitlines()
    assert (preamble, blank) == (anti_claudeism.CLI_PREAMBLE, "")
    return lines


def test_cli_prints_the_preamble_and_the_findings_and_exits_with_one(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    (cli_env / "docs" / "queue.md").write_text("큐를 만든다\n소비자 큐를 만든다\n", encoding="utf-8")

    code, out = run_cli(["-f", "docs/queue.md"], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert out == f"{anti_claudeism.CLI_PREAMBLE}\n\ndocs/queue.md:2  {QUEUE_FINDING}\n"


def test_cli_exits_with_zero_and_prints_nothing_when_clean(cli_env: Path, capsys: pytest.CaptureFixture[str]) -> None:
    (cli_env / "docs" / "queue.md").write_text("컨슈머 큐를 만든다\n", encoding="utf-8")

    assert run_cli(["-f", "docs/queue.md"], capsys) == (0, "")


def test_cli_reads_the_project_dictionary_under_the_working_directory(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_dictionary(cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME, [{"term": "큐", "as": "", "use": ""}])
    (cli_env / "docs" / "queue.md").write_text("큐\n", encoding="utf-8")

    code, out = run_cli(["-f", "docs/queue.md"], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert finding_lines(out)[0].startswith("docs/queue.md:1  ")


def test_cli_prefers_claude_project_dir_over_the_working_directory(
    cli_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    (cli_env / "docs" / "queue.md").write_text("소비자\n", encoding="utf-8")
    monkeypatch.setenv("CLAUDE_PROJECT_DIR", str(cli_env / "docs"))
    monkeypatch.chdir(tmp_path)

    _, out = run_cli(["-f", str(cli_env / "docs" / "queue.md")], capsys)

    assert finding_lines(out) == [f"queue.md:1  {QUEUE_FINDING}"]


def test_cli_judges_an_exempt_file_named_on_the_command_line(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """훅은 이 이름을 건너뛰지만, 명령줄에서 직접 지정한 파일은 검사한다."""
    target = cli_env / "tests" / anti_claudeism.SELF_TEST_NAME
    target.parent.mkdir()
    target.write_text('("소비자 큐를 만든다", "큐"),\n', encoding="utf-8")

    code, out = run_cli(["-f", str(target)], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert finding_lines(out) == [f"tests/{anti_claudeism.SELF_TEST_NAME}:1  {QUEUE_FINDING}"]


def write_consumer_files(root: Path, relatives: list[str]) -> None:
    for relative in relatives:
        path = root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("소비자\n", encoding="utf-8")


def finding_paths(out: str) -> list[str]:
    return [line.split("  ")[0] for line in finding_lines(out)]


@pytest.mark.skipif(shutil.which("git") is None, reason="git이 없는 환경")
def test_cli_walks_the_files_git_does_not_ignore(cli_env: Path, capsys: pytest.CaptureFixture[str]) -> None:
    subprocess.run(["git", "init", "-q"], cwd=cli_env, check=True)
    (cli_env / ".gitignore").write_text("ignored/\n*.log\n", encoding="utf-8")
    write_consumer_files(cli_env, ["docs/b.md", "docs/a/z.markdown", "code.py", ".agents/skills/x/SKILL.md"])
    write_consumer_files(cli_env, ["ignored/c.md", "docs/debug.log", "docs/" + anti_claudeism.DICTIONARY_NAME])
    write_consumer_files(cli_env, ["tests/" + anti_claudeism.SELF_TEST_NAME])
    (cli_env / "docs" / "image.png").write_bytes(b"\xff\xfe\x00\x80")
    (cli_env / "docs" / "big.md").write_bytes(b"a" * (anti_claudeism.MAX_FILE_BYTES + 1))

    code = anti_claudeism.main(["-r", "."])

    captured = capsys.readouterr()
    assert code == anti_claudeism.EXIT_FOUND
    assert finding_paths(captured.out) == [
        ".agents/skills/x/SKILL.md:1",
        "code.py:1",
        "docs/a/z.markdown:1",
        "docs/b.md:1",
    ]
    assert captured.err == ""


def test_cli_walks_every_file_but_dot_git_outside_a_work_tree_and_warns(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_consumer_files(cli_env, ["docs/b.md", "docs/.hidden/c.md", "docs/.git/config.md"])

    code = anti_claudeism.main(["-r", "docs"])

    captured = capsys.readouterr()
    assert code == anti_claudeism.EXIT_FOUND
    assert finding_paths(captured.out) == ["docs/.hidden/c.md:1", "docs/b.md:1"]
    assert ".gitignore를 적용하지 않고" in captured.err


def raise_missing_git(*_: object, **__: object) -> subprocess.CompletedProcess[bytes]:
    raise FileNotFoundError("git")


def refuse_repository(*_: object, **__: object) -> subprocess.CompletedProcess[bytes]:
    return subprocess.CompletedProcess([], 128, b"", b"fatal: detected dubious ownership\n")


@pytest.mark.parametrize(
    ("run", "reason"),
    [
        pytest.param(raise_missing_git, "git을 찾지 못했다", id="git-missing"),
        pytest.param(refuse_repository, "fatal: detected dubious ownership", id="git-refuses"),
    ],
)
def test_cli_warns_with_the_reason_when_git_cannot_list_files(
    cli_env: Path,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    run: Callable[..., subprocess.CompletedProcess[bytes]],
    reason: str,
) -> None:
    write_consumer_files(cli_env, ["docs/b.md"])
    monkeypatch.setattr(anti_claudeism.subprocess, "run", run)

    code = anti_claudeism.main(["-r", "docs"])

    captured = capsys.readouterr()
    assert code == anti_claudeism.EXIT_FOUND
    assert finding_paths(captured.out) == ["docs/b.md:1"]
    assert f"({reason})" in captured.err


def test_cli_judges_a_file_once_when_named_twice(cli_env: Path, capsys: pytest.CaptureFixture[str]) -> None:
    (cli_env / "docs" / "queue.md").write_text("소비자\n", encoding="utf-8")

    _, out = run_cli(["-f", "docs/queue.md", "./docs/queue.md", "-r", "docs"], capsys)

    assert finding_lines(out) == [f"docs/queue.md:1  {QUEUE_FINDING}"]


@pytest.mark.parametrize(
    ("content", "reason"),
    [
        pytest.param(b"\xff\xfe\x00\x80", "텍스트로 읽지 못해", id="not-text"),
        pytest.param(b"a" * (anti_claudeism.MAX_FILE_BYTES + 1), "크기 상한을 넘어", id="too-big"),
    ],
)
def test_cli_warns_why_it_skips_a_named_file_and_judges_the_rest(
    cli_env: Path, capsys: pytest.CaptureFixture[str], content: bytes, reason: str
) -> None:
    (cli_env / "docs" / "skipped.md").write_bytes(content)
    (cli_env / "docs" / "queue.md").write_text("소비자\n", encoding="utf-8")

    code = anti_claudeism.main(["-f", "docs/skipped.md", "docs/queue.md"])

    captured = capsys.readouterr()
    assert code == anti_claudeism.EXIT_FOUND
    assert finding_lines(captured.out) == [f"docs/queue.md:1  {QUEUE_FINDING}"]
    assert f"{reason} 건너뛴다" in captured.err
    assert "skipped.md" in captured.err


@pytest.mark.parametrize(
    "argv",
    [
        pytest.param(["--verbose"], id="unknown-option"),
        pytest.param(["-f", "docs/missing.md"], id="missing-file"),
        pytest.param(["-f", "docs"], id="directory-given-to-f"),
        pytest.param(["-r", "docs/missing"], id="missing-directory"),
    ],
)
def test_cli_exits_with_two_on_a_bad_argument(cli_env: Path, argv: list[str]) -> None:
    with pytest.raises(SystemExit) as raised:
        anti_claudeism.main(argv)

    assert raised.value.code == anti_claudeism.EXIT_ERROR


def test_cli_exits_with_two_when_no_target_is_given(cli_env: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """`--`만 넘기면 Python 3.11의 argparse가 먼저 오류로 종료한다. 대상 누락 검사를 확인하려면 `cli_main`을 직접 호출해야 한다."""
    with pytest.raises(SystemExit) as raised:
        anti_claudeism.cli_main([])

    assert raised.value.code == anti_claudeism.EXIT_ERROR
    assert "-f나 -r" in capsys.readouterr().err


def test_cli_exits_with_two_when_no_dictionary_has_entries(
    cli_env: Path, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_dictionary(tmp_path / "installed" / anti_claudeism.DICTIONARY_NAME, [])
    (cli_env / "docs" / "queue.md").write_text("소비자\n", encoding="utf-8")

    assert run_cli(["-f", "docs/queue.md"], capsys) == (anti_claudeism.EXIT_ERROR, "")


def test_cli_exits_with_two_when_it_breaks(
    cli_env: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    (cli_env / "docs" / "queue.md").write_text("소비자\n", encoding="utf-8")

    def explode(*_: object, **__: object) -> None:
        raise RuntimeError("boom")

    monkeypatch.setattr(anti_claudeism, "load_dictionary", explode)

    assert run_cli(["-f", "docs/queue.md"], capsys) == (anti_claudeism.EXIT_ERROR, "")


def test_quote_exception_excludes_only_matches_inside_the_quoted_span(tmp_path: Path) -> None:
    target = tmp_path / "doc.md"
    target.write_text("미국 경제의 소비자 물가를 본다.\n소비자 큐를 만든다.\n", encoding="utf-8")
    dictionary_path = write_dictionary(
        tmp_path / "d.json",
        [
            CONSUMER,
            {"quote": "미국 경제의 소비자 물가를 본다.", "reason": "경제 용어로서의 소비자"},
        ],
    )
    entries, ok, quotes = anti_claudeism.load_dictionary([dictionary_path])

    findings = anti_claudeism.scan(target, entries, ok, quotes)

    assert [(finding.line, finding.matched) for finding in findings] == [(2, "소비자")]


def test_quote_exception_matches_across_wrapped_lines_and_indentation(tmp_path: Path) -> None:
    target = tmp_path / "doc.md"
    target.write_text(
        "- 호출 명령 끝에는 반드시 `< /dev/null`을 붙여\n  표준 입력을 닫는다.\n",
        encoding="utf-8",
    )
    dictionary_path = write_dictionary(
        tmp_path / "d.json",
        [
            {"term": "(?<![가-힣])닫는", "as": "close의 직역", "use": ""},
            {
                "quote": "호출 명령 끝에는 반드시 `< /dev/null`을 붙여 표준 입력을 닫는다.",
                "reason": "표준 입력을 실제로 닫는 동작",
            },
        ],
    )
    entries, ok, quotes = anti_claudeism.load_dictionary([dictionary_path])

    assert anti_claudeism.scan(target, entries, ok, quotes) == []


def test_quote_exception_coexists_with_ok_and_skips_invalid_items(tmp_path: Path) -> None:
    path = tmp_path / "d.json"
    path.write_text(
        json.dumps(
            [
                CONSUMER,
                {"term": "소비", "as": "ok", "use": ""},
                {"quote": "   ", "reason": "빈 quote"},
                {"quote": 123, "reason": "문자열이 아닌 quote"},
                {"quote": "표준 입력을 닫는다."},
                {"quote": "표준  입력을\n닫는다.", "reason": "공백만 다른 중복"},
            ],
            ensure_ascii=False,
        ),
        encoding="utf-8",
    )

    entries, ok, quotes = anti_claudeism.load_dictionary([path])

    assert [entry.term for entry in entries] == ["소비자"]
    assert [pattern.pattern for pattern in ok] == ["소비"]
    assert len(quotes) == 1
    assert quotes[0].reason == "공백만 다른 중복"


def test_hook_applies_project_quote_exceptions(
    hook_env: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    write_dictionary(
        hook_env / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [{"quote": "미국 경제의 소비자 물가", "reason": "경제 용어"}],
    )
    target = hook_env / "docs" / "economy.md"
    target.write_text("미국 경제의 소비자 물가\n", encoding="utf-8")
    transcript = write_transcript(tmp_path, [user_input(), edit(str(target))])

    assert run_hook({"transcript_path": str(transcript)}, monkeypatch, capsys) == ""


def test_cli_check_unused_quotes_reports_missing_and_non_suppressing_project_quotes(
    cli_env: Path, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_dictionary(
        tmp_path / "home" / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [{"quote": "전역 사전에만 있는 문장", "reason": "전역 예외"}],
    )
    write_dictionary(
        cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [
            {"quote": "미국 경제의 소비자 물가", "reason": "실제로 억제하는 예외"},
            {"quote": "문서에서 사라진 문장", "reason": "죽은 예외"},
            {"quote": "탐지가 없는 평범한 문장", "reason": "억제하지 못하는 예외"},
        ],
    )
    (cli_env / "docs" / "doc.md").write_text("미국 경제의 소비자 물가\n탐지가 없는 평범한 문장\n", encoding="utf-8")

    # 옵션 없이 실행하면 미사용 quote를 보고하지 않는다.
    assert run_cli(["-r", "docs"], capsys) == (0, "")

    code, out = run_cli(["-r", "docs", "--check-unused-quotes"], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert out == (
        '.claude/claudeism-dictionary.json  미사용 quote: "문서에서 사라진 문장"\n'
        '.claude/claudeism-dictionary.json  미사용 quote: "탐지가 없는 평범한 문장"\n'
    )


def test_cli_check_unused_quotes_separates_findings_and_unused_quotes(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_dictionary(
        cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [{"quote": "사라진 예외", "reason": "미사용"}],
    )
    (cli_env / "docs" / "queue.md").write_text("소비자 큐\n", encoding="utf-8")

    code, out = run_cli(["-r", "docs", "--check-unused-quotes"], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert out == (
        f"{anti_claudeism.CLI_PREAMBLE}\n\n"
        f"docs/queue.md:1  {QUEUE_FINDING}\n\n"
        '.claude/claudeism-dictionary.json  미사용 quote: "사라진 예외"\n'
    )


def test_cli_project_dict_replaces_default_and_skips_itself_in_recursive_scan(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    # 기본 프로젝트 사전에는 없는 quote를 custom 경로에 둔다.
    write_dictionary(
        cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [{"quote": "기본 사전의 미사용 예외", "reason": "무시되어야 함"}],
    )
    custom_dict = write_dictionary(
        cli_env / "docs" / "exceptions.json",
        [{"quote": "미국 경제의 소비자 물가", "reason": "소비자 직역이 아닌 경제 용어"}],
    )
    (cli_env / "docs" / "economy.md").write_text("미국 경제의 소비자 물가\n", encoding="utf-8")

    code, out = run_cli(["-r", "docs", "--project-dict", str(custom_dict), "--check-unused-quotes"], capsys)

    assert (code, out) == (0, "")

    # -f로 직접 지정하면 --project-dict 파일도 검사한다(reason의 "소비자"가 탐지된다).
    code, out = run_cli(["-f", str(custom_dict), "--project-dict", str(custom_dict)], capsys)
    assert code == anti_claudeism.EXIT_FOUND
    assert finding_lines(out) == [f"docs/exceptions.json:1  {QUEUE_FINDING}"]


def test_cli_project_dict_exits_with_two_when_missing(cli_env: Path) -> None:
    with pytest.raises(SystemExit) as raised:
        anti_claudeism.main(["-r", "docs", "--project-dict", "docs/missing.json"])

    assert raised.value.code == anti_claudeism.EXIT_ERROR


@pytest.mark.parametrize(
    ("content", "expected_err"),
    [
        pytest.param(b"[{ not json", "JSON으로 읽히지 않는다", id="invalid-json"),
        pytest.param(b'{"quote": "x"}', "배열이 아니다", id="not-array"),
        pytest.param(b"null", "배열이 아니다", id="json-null"),
        pytest.param(b"\xff\xfe\x00\x80", "읽지 못했다", id="not-text"),
    ],
)
def test_cli_project_dict_exits_with_two_when_unreadable_or_invalid(
    cli_env: Path, capsys: pytest.CaptureFixture[str], content: bytes, expected_err: str
) -> None:
    bad_dict = cli_env / "docs" / "bad.json"
    bad_dict.write_bytes(content)
    (cli_env / "docs" / "doc.md").write_text("컨슈머\n", encoding="utf-8")

    code = anti_claudeism.main(["-r", "docs", "--project-dict", str(bad_dict)])

    captured = capsys.readouterr()
    assert code == anti_claudeism.EXIT_ERROR
    assert captured.out == ""
    assert expected_err in captured.err


def test_quote_exception_does_not_bridge_across_masked_markdown(tmp_path: Path) -> None:
    target = tmp_path / "doc.md"
    target.write_text(
        "표준 ⁌다른 문구⁍ 입력 소비자\n표준\n> 인용 줄\n입력 소비자\n",
        encoding="utf-8",
    )
    dictionary_path = write_dictionary(
        tmp_path / "d.json",
        [CONSUMER, {"quote": "표준 입력 소비자", "reason": "예외"}],
    )
    entries, ok, quotes = anti_claudeism.load_dictionary([dictionary_path])
    used: set[anti_claudeism.QuoteException] = set()

    findings = anti_claudeism.scan(target, entries, ok, quotes, used)

    assert [(finding.line, finding.matched) for finding in findings] == [(1, "소비자"), (4, "소비자")]
    assert used == set()


def test_quote_exception_covers_overlapping_occurrences(tmp_path: Path) -> None:
    overlap_target = tmp_path / "overlap.md"
    overlap_target.write_text("a b a b a!\n", encoding="utf-8")
    overlap_dict = write_dictionary(
        tmp_path / "overlap.json",
        [
            {"term": "a(?=!)", "as": "끝 a", "use": ""},
            {"quote": "a b a", "reason": "겹치는 예외"},
        ],
    )
    entries, ok, quotes = anti_claudeism.load_dictionary([overlap_dict])
    used: set[anti_claudeism.QuoteException] = set()

    assert anti_claudeism.scan(overlap_target, entries, ok, quotes, used) == []
    assert len(used) == 1


def test_quote_exception_handles_many_repeated_matches_linearly(tmp_path: Path) -> None:
    target = tmp_path / "many.md"
    target.write_text("소비자 예외 줄\n" * 5000 + "소비자\n", encoding="utf-8")
    dictionary_path = write_dictionary(
        tmp_path / "d.json",
        [CONSUMER, {"quote": "소비자 예외 줄", "reason": "반복 예외"}],
    )
    entries, ok, quotes = anti_claudeism.load_dictionary([dictionary_path])

    findings = anti_claudeism.scan(target, entries, ok, quotes)

    assert [(finding.line, finding.matched) for finding in findings] == [(5001, "소비자")]


def test_cli_check_unused_quotes_prints_multiline_quote_on_one_line(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    write_dictionary(
        cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [{"quote": "첫 줄\n  둘째 줄", "reason": "줄바꿈 포함"}],
    )
    (cli_env / "docs" / "doc.md").write_text("컨슈머\n", encoding="utf-8")

    code, out = run_cli(["-r", "docs", "--check-unused-quotes"], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert out == '.claude/claudeism-dictionary.json  미사용 quote: "첫 줄 둘째 줄"\n'


def test_cli_check_unused_quotes_rejects_file_only_target(cli_env: Path, capsys: pytest.CaptureFixture[str]) -> None:
    (cli_env / "docs" / "doc.md").write_text("컨슈머\n", encoding="utf-8")

    with pytest.raises(SystemExit) as raised:
        anti_claudeism.main(["-f", "docs/doc.md", "--check-unused-quotes"])

    assert raised.value.code == anti_claudeism.EXIT_ERROR
    assert "-r" in capsys.readouterr().err


def test_shipped_dictionary_keeps_whitespace_boundary_adjacent_to_mentions(tmp_path: Path) -> None:
    assert scan_text(tmp_path, "문서 축⁌예시⁍ 설명\n⁌예시⁍측 ⁌예시⁍\n") == ["축", "측"]


@pytest.mark.parametrize("content", [pytest.param("{}", id="json-object"), pytest.param("null", id="json-null")])
def test_cli_check_unused_quotes_exits_with_two_when_default_project_dict_is_invalid(
    cli_env: Path, capsys: pytest.CaptureFixture[str], content: str
) -> None:
    default_dict = cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME
    default_dict.parent.mkdir(parents=True, exist_ok=True)
    default_dict.write_text(content, encoding="utf-8")
    (cli_env / "docs" / "doc.md").write_text("컨슈머\n", encoding="utf-8")

    code = anti_claudeism.main(["-r", "docs", "--check-unused-quotes"])

    captured = capsys.readouterr()
    assert code == anti_claudeism.EXIT_ERROR
    assert captured.out == ""
    assert "배열이 아니다" in captured.err


def test_quote_exception_handles_heavily_overlapping_spans(tmp_path: Path) -> None:
    target = tmp_path / "overlap_heavy.md"
    target.write_text("소비자 " * 4000 + "\n", encoding="utf-8")
    dictionary_path = write_dictionary(
        tmp_path / "d.json",
        [CONSUMER, {"quote": " ".join(["소비자"] * 40), "reason": "겹치는 긴 예외"}],
    )
    entries, ok, quotes = anti_claudeism.load_dictionary([dictionary_path])
    used: set[anti_claudeism.QuoteException] = set()

    assert anti_claudeism.scan(target, entries, ok, quotes, used) == []
    assert len(used) == 1


def test_cli_skips_hardlinked_alias_of_default_project_dict_in_recursive_scan(
    cli_env: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    default_dict = write_dictionary(
        cli_env / ".claude" / anti_claudeism.DICTIONARY_NAME,
        [{"quote": "미국 경제의 소비자 물가", "reason": "문서에 없는 예외"}],
    )
    alias = cli_env / "docs" / "rules.json"
    alias.hardlink_to(default_dict)
    (cli_env / "docs" / "clean.md").write_text("컨슈머\n", encoding="utf-8")

    code, out = run_cli(["-r", "docs", "--check-unused-quotes"], capsys)

    assert code == anti_claudeism.EXIT_FOUND
    assert out == '.claude/claudeism-dictionary.json  미사용 quote: "미국 경제의 소비자 물가"\n'

    # --project-dict를 지정한 경우에도 기본 프로젝트 사전의 별칭은 재귀 검사에서 제외한다.
    custom_dict = write_dictionary(
        cli_env / "docs" / "custom rules.json",
        [{"quote": "미국 경제의 소비자 물가", "reason": "문서에 없는 예외"}],
    )
    code, out = run_cli(["-r", "docs", "--project-dict", str(custom_dict), "--check-unused-quotes"], capsys)
    assert code == anti_claudeism.EXIT_FOUND
    assert out == 'docs/custom rules.json  미사용 quote: "미국 경제의 소비자 물가"\n'


def test_cli_reads_utf8_bom_project_dictionary(cli_env: Path, capsys: pytest.CaptureFixture[str]) -> None:
    bom_dict = cli_env / "docs" / "bom.json"
    bom_dict.write_bytes(
        b"\xef\xbb\xbf"
        + json.dumps([{"quote": "미국 경제의 소비자 물가", "reason": "BOM 테스트"}], ensure_ascii=False).encode(
            "utf-8"
        )
    )
    (cli_env / "docs" / "economy.md").write_text("미국 경제의 소비자 물가\n", encoding="utf-8")

    assert run_cli(["-r", "docs", "--project-dict", str(bom_dict), "--check-unused-quotes"], capsys) == (0, "")
