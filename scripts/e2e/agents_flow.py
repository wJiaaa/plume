#!/usr/bin/env python3
"""拍档（Partners）完整用户流程的零干扰后台 E2E：新建 → 配置 → 私聊 → 建群 → 群聊 → 出错重试 → 中途退出再打开 → 删除。

复用 bg_driver 的隐藏隔离实例与 builtin_views 的 UIHelper，不碰鼠标焦点、不读用户真实数据。
本地起一个 OpenAI 兼容的假模型，只回一句「收到：…」；群主判断该谁回复时回一行 JSON，选 2 号成员；
打开出错开关后，带 E2E_FAIL 的请求收到 400，用来走一遍群里回复失败时的原因说明与「重试」；
打开挂起开关后，带 E2E_HANG 的成员回复只吐出半句、群主判断不回话，趁这时关掉 Plume 再用同一份数据打开，
核对没回完的回复与判断都写明被打断、可以重试，之前群主的判断也还在。
每一步都抓真实渲染帧，留在 --out 目录里供人看。

    python3 scripts/e2e/agents_flow.py --out /tmp/plume-agents-e2e [--binary 已构建的 -tags=e2e 二进制]
"""

from __future__ import annotations

import argparse
import http.server
import json
import re
import socketserver
import sys
import threading
import time
from pathlib import Path
from typing import Any, Callable, Optional

sys.path.insert(0, str(Path(__file__).resolve().parent))
from bg_driver import BackgroundPlumeSession  # noqa: E402
from builtin_views import UIHelper, build_temp_e2e_binary  # noqa: E402

REPO = Path(__file__).resolve().parents[2]
FAIL_MARK = "E2E_FAIL"
HANG_MARK = "E2E_HANG"
PARTIAL = "写到一半"
INTERRUPTED = "Plume 中途退出，回复被打断了"
MODEL = "e2e-local/e2e-mock"
ROUTE_REASON = "这类问题它更熟"


def last_user_text(messages: list[dict[str, Any]]) -> str:
    for msg in reversed(messages):
        if msg.get("role") != "user":
            continue
        content = msg.get("content")
        if isinstance(content, list):
            return " ".join(str(p.get("text", "")) for p in content if isinstance(p, dict))
        return str(content or "")
    return ""


def is_route_request(messages: list[dict[str, Any]]) -> bool:
    """群主判断的请求在系统提示里要求输出 {"pick": …}，成员回复的请求不会有。"""
    for msg in messages:
        content = msg.get("content")
        if isinstance(content, list):
            content = " ".join(str(p.get("text", "")) for p in content if isinstance(p, dict))
        if '"pick"' in str(content or ""):
            return True
    return False


class FakeModel:
    """OpenAI 兼容的流式假模型：回一句「收到：…」；群主判断时选 2 号成员；fail 为真时带 FAIL_MARK 的请求回 400；
    hang 为真时带 HANG_MARK 的成员回复只吐出 PARTIAL、群主判断什么都不回，一直挂到 release。"""

    def __init__(self) -> None:
        self.fail = False
        self.hang = False
        self.release = threading.Event()
        self.calls = 0
        self.routes = 0
        self.reply_hangs = 0
        self.route_hangs = 0
        owner = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args: Any) -> None:
                return

            def _json(self, code: int, obj: Any) -> None:
                raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self) -> None:
                self._json(200, {"object": "list", "data": [{"id": "e2e-mock", "object": "model"}]})

            def do_POST(self) -> None:
                size = int(self.headers.get("Content-Length") or 0)
                try:
                    req = json.loads(self.rfile.read(size) or b"{}")
                except ValueError:
                    req = {}
                owner.calls += 1
                messages = req.get("messages") or []
                text = last_user_text(messages)
                if owner.fail and FAIL_MARK in text:
                    self._json(400, {"error": {"message": "假模型按要求拒绝了这次请求", "type": "invalid_request_error"}})
                    return
                hang = owner.hang and HANG_MARK in text
                if is_route_request(messages):
                    owner.routes += 1
                    if hang:
                        owner.route_hangs += 1
                        owner.release.wait(120)  # 判断一直不回话，等 Plume 退出
                        return
                    reply = json.dumps({"pick": [2], "reason": ROUTE_REASON}, ensure_ascii=False)
                else:
                    reply = PARTIAL if hang else "收到：" + " ".join(text.split())[-16:]
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                self.send_header("Cache-Control", "no-cache")
                self.end_headers()
                try:
                    self._chunk({"index": 0, "delta": {"role": "assistant", "content": reply}, "finish_reason": None})
                    if hang:
                        owner.reply_hangs += 1
                        owner.release.wait(120)  # 吐出半句就停住，等 Plume 退出
                        return
                    self._chunk({"index": 0, "delta": {}, "finish_reason": "stop"})
                    self.wfile.write(b"data: [DONE]\n\n")
                    self.wfile.flush()
                except OSError:
                    return  # 应用退出时连接已断

            def _chunk(self, choice: dict[str, Any]) -> None:
                ch = {"id": "chatcmpl-agents", "object": "chat.completion.chunk", "choices": [choice]}
                self.wfile.write(f"data: {json.dumps(ch, ensure_ascii=False)}\n\n".encode("utf-8"))
                self.wfile.flush()

        socketserver.ThreadingTCPServer.allow_reuse_address = True
        self.server = socketserver.ThreadingTCPServer(("127.0.0.1", 0), Handler)
        self.server.daemon_threads = True
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    @property
    def base_url(self) -> str:
        return f"http://127.0.0.1:{self.server.server_address[1]}"

    def close(self) -> None:
        self.server.shutdown()
        self.server.server_close()


def seed_home(home: Path, base_url: str) -> None:
    home.mkdir(parents=True, exist_ok=True)
    prefs = {
        "onboardingCompleted": True,
        "onboardingVersion": 99,
        "theme": "light",
        "reduceMotion": "on",
        "model": MODEL,
    }
    (home / "preferences.json").write_text(json.dumps(prefs), encoding="utf-8")
    model = {"modelId": "e2e-mock", "name": "E2E Mock Model", "contextWindow": 128000, "maxOutputTokens": 4096, "supportsTools": True}
    provider = {"id": "e2e-local", "name": "E2E Local Mock", "api": "openai-chat-completions", "baseUrl": base_url, "enabled": True, "models": [model]}
    (home / "providers.json").write_text(json.dumps({"version": 1, "providers": [provider]}), encoding="utf-8")


class Flow:
    """按用户的操作顺序驱动界面；找不到东西时带上当前可见文字和截图再失败。"""

    def __init__(self, ui: UIHelper, home: Path, fake: FakeModel) -> None:
        self.ui = ui
        self.home = home
        self.fake = fake
        self.log: list[str] = []
        self.first = self.second = self.gid = ""
        self.ids: dict[str, str] = {}
        self.calls_at_quit = 0

    # --- 查找 ---

    def nodes(self) -> list[dict[str, Any]]:
        return self.ui.nodes()

    @staticmethod
    def text_of(n: dict[str, Any]) -> str:
        return " ".join(str(n.get(k) or "").strip() for k in ("label", "text", "value") if n.get(k))

    def pick(self, pred: Callable[[dict[str, Any]], bool]) -> Optional[dict[str, Any]]:
        return next((n for n in self.nodes() if pred(n)), None)

    def wait(self, desc: str, pred: Callable[[dict[str, Any]], bool], timeout: float = 10.0) -> dict[str, Any]:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            hit = self.pick(pred)
            if hit is not None:
                return hit
            time.sleep(0.15)
        self.fail(f"等不到：{desc}")
        raise AssertionError(desc)

    def key(self, exact: str, timeout: float = 10.0) -> dict[str, Any]:
        return self.wait(f"key={exact}", lambda n: str(n.get("key") or "") == exact, timeout)

    def key_prefix(self, prefix: str, timeout: float = 10.0) -> dict[str, Any]:
        return self.wait(f"key^={prefix}", lambda n: str(n.get("key") or "").startswith(prefix), timeout)

    def texts(self, sub: str) -> list[dict[str, Any]]:
        return [n for n in self.nodes() if sub in self.text_of(n)]

    def wait_count(self, desc: str, sub: str, count: int, timeout: float = 20.0) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if len(self.texts(sub)) >= count:
                return
            time.sleep(0.2)
        self.fail(f"等不到 {count} 处「{sub}」：{desc}（现在 {len(self.texts(sub))} 处）")

    def gone(self, desc: str, pred: Callable[[dict[str, Any]], bool], timeout: float = 8.0) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if self.pick(pred) is None:
                return
            time.sleep(0.15)
        self.fail(f"应已消失：{desc}")

    # --- 操作 ---

    def click(self, node: dict[str, Any]) -> None:
        self.ui.click(node)
        self.ui.tick_animation(0.3)

    def open_by(self, prefix: str, expect: str) -> None:
        """点 key 以 prefix 开头的按钮，等 key 为 expect 的界面出现；没出现就记下按钮状态重新找一次再点。"""
        for attempt in range(3):
            node = self.key_prefix(prefix)
            self.click(node)
            deadline = time.monotonic() + 2.0
            while time.monotonic() < deadline:
                if self.pick(lambda n: str(n.get("key") or "") == expect) is not None:
                    if attempt:
                        self.note(f"注意：点 {prefix} 第 {attempt + 1} 次才打开 {expect}")
                    return
                time.sleep(0.15)
            self.note(f"点 {prefix} 后没出现 {expect}：bounds={node.get('bounds')} states={node.get('states')}")
        self.fail(f"点 {prefix} 打不开 {expect}")

    def type_into(self, node: dict[str, Any], text: str, enter: bool = False) -> None:
        self.ui.click(node)
        self.ui.cli.type_text(text, window=self.ui.main_wid)
        if enter:
            self.ui.cli.key("Enter", window=self.ui.main_wid)
        self.ui.settle()

    def snap(self, name: str) -> None:
        self.ui.snap(name)
        self.note(f"截图 {name}")

    def note(self, line: str) -> None:
        print(line, flush=True)
        self.log.append(line)

    def fail(self, why: str) -> None:
        try:
            self.ui.snap("failure")
        except Exception:  # noqa: BLE001 - 截图失败不掩盖原始错误
            pass
        labels = [self.text_of(n) for n in self.nodes() if self.text_of(n)]
        raise AssertionError(f"{why}\n可见文字（前 80 项）：{labels[:80]}")

    def data_has(self, text: str) -> bool:
        for path in self.home.rglob("*.json"):
            try:
                if text in path.read_text(encoding="utf-8", errors="ignore"):
                    return True
            except OSError:
                continue
        return False

    def wait_fake(self, desc: str, ok: Callable[[], bool], timeout: float = 20.0) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if ok():
                return
            time.sleep(0.1)
        self.fail(f"假模型等不到：{desc}")

    def group_log(self, name: str) -> list[dict[str, Any]]:
        """读拍档目录里这个群的 <群组 ID><name>（消息 .jsonl 或安排日志 .plan.jsonl），跳过写坏的行。"""
        out: list[dict[str, Any]] = []
        for path in self.home.rglob(f"{self.gid}{name}"):
            for line in path.read_text(encoding="utf-8", errors="ignore").splitlines():
                try:
                    out.append(json.loads(line))
                except ValueError:
                    continue
        return out

    def wait_data(self, desc: str, text: str, present: bool = True, timeout: float = 6.0) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if self.data_has(text) == present:
                return
            time.sleep(0.2)
        self.fail(f"数据里{'应有' if present else '不应再有'}「{text}」：{desc}")

    # --- 流程 ---

    def segment(self, prefix: str, labels: tuple[str, ...]) -> dict[str, Any]:
        return self.wait(
            f"{prefix} 里的 {labels}",
            lambda n: str(n.get("key") or "").startswith(prefix) and self.text_of(n) in labels,
        )

    def new_agent_in_dialog(self) -> str:
        dialog = self.key("bots-newbot")
        name_in = self.key("bots-newbot-name")
        default_name = str(name_in.get("placeholder") or "")
        self.note(f"新建弹窗：默认名字「{default_name}」")
        if not default_name:
            self.fail("名字占位应是头像对应的动物名")
        self.key("bots-newbot-model")
        self.snap("new_agent_dialog")
        self.click(self.key("bots-newbot-ok"))
        self.gone("新建弹窗", lambda n: n.get("id") == dialog.get("id") or str(n.get("key") or "") == "bots-newbot")
        return default_name

    def run(self) -> None:
        ui = self.ui
        # 0. 新装用户没动过侧栏设置时，拍档入口默认就在「新对话」下方的快捷列表里，和插件市场并列。
        entry = self.wait("快捷列表里的拍档入口", lambda n: str(n.get("key") or "").startswith("shortcut-") and "bots" in str(n.get("key") or ""))
        self.note(f"拍档入口在快捷列表：{entry.get('key')}")
        self.snap("00_home_sidebar")
        ui.open_rail_page(("拍档", "Partners"), slot_key_contains="bots")
        self.key("bots-empty")
        self.snap("01_empty")

        # 1. 新建：空页上的按钮直接打开新建弹窗；不填名字就用头像的动物名，模型默认选好。
        self.click(self.key("bots-empty-new"))
        first = self.new_agent_in_dialog()
        row = self.wait(f"左栏出现「{first}」", lambda n: str(n.get("key") or "").startswith("bots-row-") and first in self.text_of(n))
        agent_a = str(row.get("key") or "").removeprefix("bots-row-").split("-")[0]
        self.note(f"新建成功：{first}（{agent_a}）")
        self.wait_data("新建的拍档写进插件数据", first)

        # 2. 配置：改描述，不点保存，停手后自动存。
        self.click(self.segment("bots-hdr-tabs-", ("配置", "Config", "Settings")))
        desc = self.key_prefix("bots-cfg-desc-")
        if ui.find(labels=("保存", "Save")) is not None:
            self.fail("配置页不该再有保存按钮")
        self.type_into(desc, "负责写周报")
        self.wait_data("停手后自动保存描述", "负责写周报")
        self.snap("02_config_autosaved")

        # 3. 私聊：输入框发一句，假模型回话。
        self.click(self.segment("bots-hdr-tabs-", ("对话", "Chat")))
        composer = self.wait(
            "私聊输入框",
            lambda n: str(n.get("role") or "") in ("textArea", "textField", "textbox") and "bots-search" not in str(n.get("key") or ""),
        )
        self.type_into(composer, "你好，介绍一下自己", enter=True)
        self.wait_count("私聊回复", "收到：", 1)
        self.snap("03_private_chat")

        # 4. 建群：只有一个拍档时，建群弹窗里直接新建第二个，回来时已经勾上。
        self.click(self.key("bots-groups-new"))
        self.key("bots-newgroup")
        self.snap("04_new_group_one_agent")
        self.click(self.key("bots-newgroup-newagent"))
        second = self.new_agent_in_dialog()
        self.key("bots-newgroup")
        for pick in [n for n in self.nodes() if str(n.get("key") or "").startswith("bots-newgroup-pick-")]:
            if "checked" not in (pick.get("states") or []) and not pick.get("checked"):
                self.click(pick)
        self.type_into(self.key("bots-newgroup-name"), "周会")
        # 群主默认是第一个勾上的成员（回来时已勾上的新拍档），名字旁标「群主」；小标在成员行里，看截图。
        self.wait_count("建群弹窗说明群主做什么", "由群主判断该谁回复", 1)
        self.snap("05_new_group_ready")
        self.click(self.key("bots-newgroup-ok"))
        self.gone("建群弹窗", lambda n: str(n.get("key") or "") == "bots-newgroup")
        self.note(f"建群成功：{first} + {second}")
        grow = self.wait("左栏的群", lambda n: re.fullmatch(r"bots-grow-g[0-9a-f]{12}", str(n.get("key") or "")) is not None)
        self.gid = str(grow.get("key") or "").removeprefix("bots-grow-")
        row_b = self.wait(f"左栏「{second}」", lambda n: str(n.get("key") or "").startswith("bots-row-") and second in self.text_of(n))
        self.first, self.second = first, second
        self.ids = {first: agent_a, second: str(row_b.get("key") or "").removeprefix("bots-row-").split("-")[0]}

        # 5. 群聊：没 @ 人时群主判断该谁回复（假模型选 2 号成员），交给了谁、为什么写在右侧「回复进度」里，不进聊天。
        group_composer = self.wait(
            "群聊输入框",
            lambda n: str(n.get("role") or "") in ("textArea", "textField", "textbox") and "bots-search" not in str(n.get("key") or ""),
        )
        before = len(self.texts("收到："))
        self.type_into(group_composer, "大家好，这周的重点是什么", enter=True)
        self.wait_count("群主安排的那位回复", "收到：", before + 1, timeout=30)
        # 先勾上的是回来时的新拍档，它是群主；假模型选 2 号，也就是先建的那位。
        self.wait_count("回复进度写明群主安排了谁", f"群主 {second} 安排 {first} 回复", 1)
        self.wait_count("回复进度写明群主的理由", ROUTE_REASON, 1)
        self.wait_count("只排了群主选的一位", "已回复 1 / 1", 1)
        if self.texts('"pick"'):
            self.fail("群主的判断结果不该出现在聊天里")
        self.note(f"群主判断了 {self.fake.routes} 次：群主 {second} 安排 {first} 回复")
        self.snap("06_group_chat")

        # 6. 出错：@所有人 时两位都回复，假模型都拒绝，群里写明原因并给「重试」；恢复后点重试补上一位。
        self.fake.fail = True
        self.type_into(group_composer, f"@所有人 {FAIL_MARK} 再说一次", enter=True)
        self.wait_count("失败原因", "出错了", 1, timeout=30)
        retry = self.wait("重试按钮", lambda n: str(n.get("role") or "") == "button" and self.text_of(n) in ("重试", "Retry"))
        self.snap("07_group_error")
        self.fake.fail = False
        before = len(self.texts("收到："))
        self.click(retry)
        self.wait_count("重试后补上回复", "收到：", before + 1, timeout=30)
        # 回复进度按成员算：重试成功的那位算已回复，另一位仍是出错。
        self.wait_count("进度只把成功的算已回复", "已回复 1 / 2，1 位出错", 1)
        self.snap("08_group_retried")

        # 7. 中途退出：一位成员回到一半、群主正在判断时关掉 Plume；重新打开后的核对见 after_restart。
        self.fake.hang = True
        self.type_into(group_composer, f"@{first} {HANG_MARK} 写一份长报告", enter=True)
        self.wait_fake("成员回到一半", lambda: self.fake.reply_hangs >= 1)
        self.type_into(group_composer, f"{HANG_MARK} 大家怎么看", enter=True)
        self.wait_fake("群主正在判断", lambda: self.fake.route_hangs >= 1)
        self.wait_count("界面显示群主正在判断", f"群主 {second} 正在判断该谁回复", 1)
        self.calls_at_quit = self.fake.calls
        self.snap("09_in_flight_before_quit")

    def after_restart(self) -> None:
        """重新打开后：没回完的回复与判断写明被打断、不会自己重跑，之前群主的判断还在；点重试由群主补上回复。"""
        ui, first, second = self.ui, self.first, self.second
        ui.open_rail_page(("拍档", "Partners"), slot_key_contains="bots")
        self.click(self.key(f"bots-grow-{self.gid}"))
        self.wait_count("没回完的两位都写明被打断", INTERRUPTED, 2, timeout=30)
        self.wait_count("回复进度写明判断被打断、改由群主回复", f"判断被打断，由群主 {second} 回复", 1)
        msgs = self.group_log(".jsonl")
        cut = [m for m in msgs if m.get("reason") == "interrupted"]
        if sorted(m.get("author") for m in cut) != sorted(self.ids.values()):
            self.fail(f"被打断的应是 {first} 和群主 {second} 各一条：{cut}")
        partial = next((m.get("text") for m in cut if m.get("author") == self.ids[first]), "")
        self.note(f"{first} 写到一半的内容：{partial or '（宿主没留下流到一半的文字）'}")
        if partial and PARTIAL not in partial:
            self.fail(f"留下的应是流到一半的那段：{partial!r}")
        if not any((e.get("route") or {}).get("error") == "interrupted" for e in self.group_log(".plan.jsonl")):
            self.fail("安排日志里应记下判断被打断")
        self.snap("10_after_restart")
        # 往前翻到第一轮：群主当时的判断和理由都还在。
        for _ in range(4):
            if self.texts(f"群主 {second} 安排 {first} 回复"):
                break
            self.click(self.key(f"bots-flow-prev-{self.gid}"))
        self.wait_count("重启后第一轮群主的判断还在", f"群主 {second} 安排 {first} 回复", 1)
        self.wait_count("判断的理由也还在", ROUTE_REASON, 1)
        self.snap("11_route_restored")
        if self.fake.calls != self.calls_at_quit:
            self.fail(f"重新打开后不该自己重跑：退出时 {self.calls_at_quit} 次请求，现在 {self.fake.calls} 次")
        # 群主那张卡上点重试，由群主补上回复。
        seq = next(m.get("seq") for m in cut if m.get("author") == self.ids[second])
        before = len(self.texts("收到："))
        self.click(self.key(f"bots-msg-{self.gid}-{seq}-retry"))
        self.wait_count("群主重试后补上回复", "收到：", before + 1, timeout=30)
        self.snap("12_owner_retried_after_restart")

        # 8. 删除：群和拍档都在「配置」里删，确认框一句话说清后果。
        self.click(self.segment("bots-ghdr-tabs-", ("配置", "Config", "Settings")))
        self.open_by("bots-gcfg-delete-", "bots-gdelete-confirm")
        self.snap("13_delete_group_confirm")
        self.click(self.key("bots-gdelete-ok"))
        self.gone("群行", lambda n: str(n.get("key") or "").startswith("bots-grow-"))
        if self.group_log(".jsonl") or self.group_log(".plan.jsonl"):
            self.fail("删群后消息与安排日志都应删掉")

        for name in (second, first):
            row = self.wait(f"左栏「{name}」", lambda n, nm=name: str(n.get("key") or "").startswith("bots-row-") and nm in self.text_of(n))
            self.click(row)
            self.click(self.segment("bots-hdr-tabs-", ("配置", "Config", "Settings")))
            self.open_by("bots-cfg-delete-", "bots-delete-confirm")
            if name == second:
                self.snap("14_delete_agent_confirm")
            self.click(self.key("bots-delete-ok"))
            self.gone(f"「{name}」的行", lambda n, nm=name: str(n.get("key") or "").startswith("bots-row-") and nm in self.text_of(n))
        self.key("bots-empty")
        self.snap("15_all_deleted")
        self.note(f"假模型共收到 {self.fake.calls} 次请求")

    def save(self, out: Path, sess: BackgroundPlumeSession, app_log: str) -> None:
        (out / "flow.log").write_text("\n".join(self.log), encoding="utf-8")
        if sess.log_path and sess.log_path.exists():
            (out / app_log).write_text(sess.log_path.read_text(errors="replace"), encoding="utf-8")


def main(argv: Optional[list[str]] = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--out", default="/tmp/plume-agents-e2e")
    ap.add_argument("--binary", default="")
    ap.add_argument("--keep", action="store_true", help="保留隔离目录便于排查")
    args = ap.parse_args(argv)
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    binary = Path(args.binary) if args.binary else build_temp_e2e_binary(REPO, out / "bin")

    fake = FakeModel()
    home = out / "home"
    if home.exists():
        import shutil

        shutil.rmtree(home)
    seed_home(home, fake.base_url)
    try:
        with BackgroundPlumeSession(REPO, binary=binary, home_dir=home, keep_tmp=args.keep, ready_timeout=40.0) as sess:
            flow = Flow(UIHelper(sess.client, sess.window_id, out), home, fake)
            try:
                flow.run()
            finally:
                flow.save(out, sess, "app.log")
        # 关掉时还挂着的请求放掉；重新打开后一切照常回复。
        fake.hang = False
        fake.release.set()
        with BackgroundPlumeSession(REPO, binary=binary, home_dir=home, keep_tmp=args.keep, ready_timeout=40.0) as sess:
            flow.ui = UIHelper(sess.client, sess.window_id, out)
            try:
                flow.after_restart()
            finally:
                flow.save(out, sess, "app_restarted.log")
    finally:
        fake.close()
    print("拍档完整流程走通。截图与日志在", out)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
