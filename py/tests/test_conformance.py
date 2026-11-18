"""conformance 一致性测试 —— 加载 ../../conformance/cases.json（双端唯一断言事实源），
断言值逐字取自 JSON，本文件零内联期望（改断言先改 cases.json）。"""

import json
from contextlib import contextmanager
from pathlib import Path

import pytest
from mock_store import mock_store
from store_mcp import filter_archived
from test_mcp import make_session

_CASES = Path(__file__).resolve().parents[2] / "conformance" / "cases.json"
cases = json.loads(_CASES.read_text(encoding="utf-8"))


def parse(result):
    """从 tool result 的首个 content 中解析 JSON，并先断言 content 非空。"""
    assert result.content, "必须有 content"
    return json.loads(result.content[0].text)


@pytest.mark.anyio
async def test_surface_tool_names():
    """工具面：注册的工具名集合与数量与 cases.json surface 一致。"""
    store, _ = mock_store()
    async with await make_session(store) as s:
        tools = (await s.list_tools()).tools
        assert sorted(t.name for t in tools) == cases["surface"]["expected_tool_names"]
        assert len(tools) == cases["surface"]["expected_count"]


@pytest.mark.anyio
async def test_get_projection_and_miss():
    """get：命中时按投影取数并落到 query_one；未命中返回 miss_code 错误。"""
    store, calls = mock_store()
    async with await make_session(store) as s:
        r = await s.call_tool(cases["get"]["tool"], cases["get"]["args"])
        assert not r.is_error
        assert parse(r) == cases["get"]["hit_data"]
        op, q, params = calls[0]
        assert op == cases["get"]["expected_op"]["py"]
        assert q == cases["get"]["expected_q"]
        assert params == cases["get"]["expected_params"]

        miss = await s.call_tool(cases["get"]["tool"], cases["get"]["miss_args"])
        assert miss.is_error
        assert parse(miss)["code"] == cases["get"]["miss_code"]


@pytest.mark.anyio
async def test_list_q_handling():
    """list：不带 q 走空查询操作，带 q 时 q 与参数按 cases.json 透传。"""
    store, calls = mock_store()
    async with await make_session(store) as s:
        await s.call_tool(cases["list"]["tool"], {})
        await s.call_tool(cases["list"]["tool"], cases["list"]["with_q_args"])
        assert calls[0][0] == cases["list"]["empty_q_op"]["py"]
        assert calls[0][1] == cases["list"]["empty_q_expected"]
        assert calls[1][1] == cases["list"]["with_q_expected_q"]
        assert calls[1][2] == cases["list"]["with_q_expected_params"]


@pytest.mark.anyio
async def test_create_body_validation():
    """create：合法 body 落到 insert；非法 body 返回 bad_code 校验错误。"""
    store, calls = mock_store()
    async with await make_session(store) as s:
        await s.call_tool(cases["create"]["tool"], cases["create"]["args"])
        op, name, body = calls[0]
        assert op == cases["create"]["expected_op"]["py"]
        assert name == cases["create"]["expected_q"]
        assert body == cases["create"]["expected_params"]
        bad = await s.call_tool(cases["create"]["tool"], cases["create"]["bad_args"])
        assert parse(bad)["code"] == cases["create"]["bad_code"]


@pytest.mark.anyio
async def test_update_and_remove_id_field():
    """update/remove：操作、目标 collection、条件参数按 cases.json 逐项对齐。"""
    store, calls = mock_store()
    async with await make_session(store) as s:
        await s.call_tool(cases["update"]["tool"], cases["update"]["args"])
        await s.call_tool(cases["remove"]["tool"], cases["remove"]["args"])
        assert calls[0][0] == cases["update"]["expected_op"]["py"]
        assert calls[0][1] == cases["update"]["expected_q"]
        assert calls[0][2] == cases["update"]["expected_params"]
        assert calls[0][3] == cases["update"]["expected_set"]
        assert calls[1][0] == cases["remove"]["expected_op"]["py"]
        assert calls[1][2] == cases["remove"]["expected_params"]


@pytest.mark.anyio
async def test_query_profile_passthrough():
    """query：参数透传给 store 且必须在 text2query 档内执行。"""
    store, calls = mock_store()
    entered = []

    @contextmanager
    def t2q():
        """text2query 桩：进入时记标记，供断言 query 在其档内执行。"""
        entered.append(True)
        yield

    async with await make_session(store, text2query=t2q) as s:
        r = await s.call_tool(cases["query"]["tool"], cases["query"]["args"])
        assert not r.is_error
        assert entered, "query 必须在 text2query 档内执行"
        op, q, params = calls[0]
        assert op == cases["query"]["expected_op"]["py"]
        assert q == cases["query"]["expected_q"]
        assert params == cases["query"]["expected_params"]


@pytest.mark.anyio
async def test_error_mappings():
    """错误映射：稳定前缀→planError、权限错→permission_denied、profile 违规→
    profile_violation、宿主反馈事件→主码 planError + detailCode 标注。"""
    store, _ = mock_store()

    async def boom(q, params=None, route_override=None):
        """抛带稳定前缀的异常，触发 plan_error 映射。"""
        raise ValueError(cases["errors"]["stable_prefix"] + "深度超限")

    store.query = boom

    async with await make_session(store) as s:
        r = await s.call_tool(cases["query"]["tool"], cases["query"]["args"])
        assert r.is_error
        err = parse(r)
        assert err["code"] == cases["errors"]["plan_error_code"]
        assert cases["errors"]["stable_prefix"] in err["message"]

    s2, _ = mock_store()

    class PermissionError(Exception):
        pass

    async def denied(q, params=None, route_override=None):
        """抛权限异常，触发 permission_denied 映射。"""
        raise PermissionError("denied")

    s2.query_one = denied
    async with await make_session(s2) as s:
        r = await s.call_tool(cases["get"]["tool"], cases["get"]["args"])
        assert parse(r)["code"] == cases["errors"]["permission_code"]

    s3, _ = mock_store()

    class ProfileViolation(Exception):
        pass

    async def blocked(q, params=None, route_override=None):
        """抛 profile 违规异常，触发 profile_violation 映射。"""
        raise ProfileViolation("blocked")

    s3.query_one = blocked
    async with await make_session(s3) as s:
        r = await s.call_tool(cases["get"]["tool"], cases["get"]["args"])
        assert parse(r)["code"] == cases["errors"]["profile_code"]

    # spec/03 判定链第 1 层：宿主反馈事件（type=profile_blocked）也必须被消费
    s4, _ = mock_store()

    class FeedbackEvent(Exception):
        pass

    async def feedback_blocked(q, params=None, route_override=None):
        """抛宿主反馈事件异常，触发 planError + detailCode 映射。"""
        e = FeedbackEvent("profile blocked by core")
        e.type = cases["errors"]["profile_blocked_event_type"]
        raise e

    s4.query_one = feedback_blocked
    async with await make_session(s4) as s:
        r = await s.call_tool(cases["get"]["tool"], cases["get"]["args"])
        assert r.is_error
        # 主码回旧值 planError，事件语义放 detailCode（老码原地不动）
        assert parse(r)["code"] == cases["errors"]["plan_error_code"]
        assert parse(r)["detailCode"] == cases["errors"]["profile_blocked_detail_code"]


def test_archive_filter_pure():
    """filter_archived 纯函数：输入输出与 cases.json archive_filter 一致。"""
    assert (
        filter_archived(cases["archive_filter"]["input"])
        == cases["archive_filter"]["expected"]
    )
