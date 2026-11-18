"""映射矩阵：每档错误语义 → MCP 协议面 code（A3「可程序化区分」验收）。

直接调纯函数 error_of（无需真实库/SDK），用例与 node/test/error-matrix.test.js 同构。
规范依据：spec/03-errors-context.md（Permission ⇒ permissionDenied；NoContext ⇒ noContext）。
"""

from store_mcp import error_of


def _named(name: str, message: str) -> Exception:
    """显式 name 的异常（跨包安全：判定按 name/code，不依赖 isinstance）。"""
    e = Exception(message)
    e.name = name
    return e


def test_matrix_permission_to_permission_denied():
    """显式 name=PermissionError 的异常映射为 permissionDenied。"""
    assert (
        error_of(_named("PermissionError", "无访问权限"))["code"] == "permissionDenied"
    )


def test_matrix_no_context_to_no_context():
    """NoContextError（按 name）与 code=no_context（按 code）均映射为 noContext。"""
    assert error_of(_named("NoContextError", "上下文缺失"))["code"] == "noContext"
    by_code = Exception("上下文缺失")
    by_code.code = "no_context"
    assert error_of(by_code)["code"] == "noContext"


def test_matrix_core_prefix_channels():
    """第二轮兼容化：主码仍回旧值 planError，具体语义放 detailCode（老码原地不动）。"""
    r = error_of(Exception("ERR_PERMISSION:RBAC:无权写入"))
    assert r["code"] == "planError"
    assert r["detailCode"] == "permissionDenied"
    r = error_of(Exception("ERR_NO_CONTEXT:上下文缺失"))
    assert r["code"] == "planError"
    assert r["detailCode"] == "noContext"

    r = error_of(Exception("ERR_NOT_FOUND:行不存在"))
    assert r["code"] == "planError"
    assert r["detailCode"] == "not_found"
    assert r["message"] == "ERR_NOT_FOUND:行不存在"

    r = error_of(Exception("ERR_RESOURCE_NOT_FOUND:资源无任何可读副本"))
    assert r["code"] == "planError"
    assert r["detailCode"] == "not_found"

    by_code = Exception("行不存在")
    by_code.code = "ERR_NOT_FOUND"
    assert error_of(by_code)["code"] == "planError"
    assert error_of(by_code)["detailCode"] == "not_found"


def test_matrix_other_to_plan_error():
    """未识别语义的普通异常兜底映射为 planError，message 原样透传。"""
    r = error_of(Exception("boom"))
    assert r["code"] == "planError"
    assert r["message"] == "boom"
