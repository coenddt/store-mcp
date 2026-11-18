"""anyio pytest 插件配置：asyncio 后端（mcp SDK 依赖 anyio，自带 pytest 插件）。"""

import pytest


@pytest.fixture
def anyio_backend():
    """固定 anyio 后端为 asyncio，避免 trio 引入无关行为差异。"""
    return "asyncio"
