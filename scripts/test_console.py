"""Exercise the local generator and per-service retries with Chromium and Playwright."""
from itertools import product
import json
import os
from pathlib import Path
import shutil
import subprocess
import argparse
import tempfile

from playwright.sync_api import sync_playwright


def validate_pair(fields, binary, directory):
    contents = {}
    for i, role in enumerate(("relay", "agent")):
        config = directory / (role + ".yaml")
        contents[role] = fields.nth(i).input_value()
        config.write_text(contents[role], encoding="utf-8")
        subprocess.run([binary, "validate", "-mode", role, "-config", config],
                       check=True, stdout=subprocess.DEVNULL)
    return contents


def check_url_parity(page, binary, directory):
    # Compare production validators directly. The fixed fixtures separately
    # assert the expected decision, even if both validators make the same error.
    hosts = ("example.org", "us--east.example.org", "例子.测试", "localhost",
             "127.0.0.1", "127.1", "１２７.１", "[::1]", "[fe80::1%25eth%30]",
             "[fe80::1%25eth%252e]", "[fe80::1%25en0]", "xn--fsqu00a.example")
    paths = ("/mcp", "/a%23b", "/a\x01z", "/a%ZZ", "/sse?q=a%20b", "/mcp#part")
    urls = [f"{scheme}://{auth}{host}{port}{path}" for scheme, auth, host, port, path
            in product(("http", "https"), ("", "user:p%40ss@"), hosts,
                       ("", ":8443", ":65536"), paths)]
    config = directory / "parity.json"
    mismatches = []
    for mode in ("relay", "http", "sse"):
        relay = mode == "relay"
        decisions = page.evaluate(
            "([urls, relay]) => urls.map(url => !!httpAddress(url, relay))", [urls, relay])
        for raw, browser_ok in zip(urls, decisions, strict=True):
            upstream = {"type": "http" if relay else mode,
                        "url": "http://localhost/mcp" if relay else raw}
            doc = {"relay": raw if relay else "https://example.org", "name": "home",
                   "token": "x" * 64, "mcpServers": {"demo": upstream}}
            config.write_text(json.dumps(doc, ensure_ascii=False), encoding="utf-8")
            result = subprocess.run([binary, "validate", "-mode", "agent", "-config", config],
                                    capture_output=True, text=True, timeout=5)
            if result.returncode:
                expected = "relay URL" if relay else "invalid HTTP or SSE service"
                assert result.returncode == 1 and expected in result.stderr, result.stderr
            if browser_ok != (result.returncode == 0):
                mismatches.append((mode, raw, browser_ok, result.returncode == 0))
    assert not mismatches, (len(mismatches), mismatches[:10])
    print(f"Browser / Go URL parity passed ({len(urls)} URLs x 3 modes)")


def check_generator(page, binary, directory):
    matrix = Path(__file__).resolve().parents[1] / "testdata" / "urls.json"
    cases = json.loads(matrix.read_text(encoding="utf-8"))

    def dismiss(dialog):
        dialog.dismiss()

    page.on("dialog", dismiss)
    for mode in ("relay", "http", "sse"):
        for case in cases:
            url = case["url"]
            page.click("#generate")
            if mode == "relay":
                page.fill("#relayURL", url)
                expected = case.get("relayOutput", url)
                valid = case["relay"]
            else:
                page.select_option("#transport", mode)
                page.fill("#upstream", url)
                expected = url
                valid = case["upstream"]
            page.click("#build")
            fields = page.locator("#files textarea")
            assert fields.count() == (2 if valid else 0), (mode, url, valid)
            if valid:
                agent = validate_pair(fields, binary, directory)["agent"]
                assert json.dumps(expected, ensure_ascii=False) in agent, (mode, url)
                if mode != "relay":
                    assert 'type: "' + mode + '"' in agent
            page.click("#close")
            page.locator("#files").wait_for(state="hidden")

    # Local modes share the generated Relay grants but need no upstream URL.
    source = {"mcpServers": {"demo": {"command": "demo"}, "unused": {"type": "unsupported"}}}
    (directory / ".mcp.json").write_text(json.dumps(source), encoding="utf-8")
    for mode in ("stdio", "include"):
        page.click("#generate")
        page.fill("#upstream", "https://example.org/%ZZ")
        page.select_option("#transport", mode)
        if mode == "stdio":
            page.fill("#args", '[1]')
            page.click("#build")
            assert page.locator("#files textarea").count() == 0
            page.fill("#args", '["hello world","--json"]')
        else:
            page.fill("#prefix", "work-")
        page.click("#build")
        pair = validate_pair(page.locator("#files textarea"), binary, directory)
        if mode == "stdio":
            assert 'args: ["hello world","--json"]' in pair["agent"]
        else:
            assert 'only: ["demo"]' in pair["agent"]
            assert 'home/work-demo/hello' in pair["relay"]
        page.click("#close")
    page.remove_listener("dialog", dismiss)
    print(f"URL matrix passed ({len(cases)} cases x 3 modes)")


def check_session_and_builder(page, binary, directory):
    page.set_viewport_size({"width": 390, "height": 844})
    page.reload()
    page.locator("#access #generate").wait_for()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.click("#generate")
    assert page.input_value("#relayURL") == "http://127.0.0.1"
    page.click("#draft details summary")
    for name, char in [("adminKey", "a"), ("deviceKey", "b"), ("clientKey", "c")]:
        page.fill("#" + name, char * 32)
    page.fill("#tools", "")
    page.check("#resources")
    page.click("#httpFields summary")
    page.fill("#headers", '{"X-Test":"ok"}')
    page.click("#addService")
    page.click("#build")
    assert page.locator("#files textarea").count() == 2
    page.fill("#service", "demo")
    page.click("#build")
    assert "重复" in page.inner_text("#draftError")
    page.fill("#service", "office")
    page.select_option("#transport", "stdio")
    page.fill("#env", '{"MODE":"local"}')
    page.check("#prompts")
    page.click("#build")
    pair = validate_pair(page.locator("#files textarea"), binary, directory)
    assert "home/demo/@resources" in pair["relay"] and "home/office/@prompts" in pair["relay"]
    assert '"MODE":"local"' in pair["agent"] and '"X-Test":"ok"' in pair["agent"]
    assert "a"*32 in pair["relay"] and "b"*32 in pair["agent"]
    assert "a"*32 not in pair["agent"] and "c"*32 not in pair["agent"]
    client = json.loads(page.inner_text("#files pre"))["mcpServers"]["home"]
    assert client == {"type": "http", "url": "http://127.0.0.1/mcp",
                      "headers": {"Authorization": "Bearer " + "c"*32}}
    assert page.evaluate("document.querySelector('#builder').scrollWidth <= innerWidth")
    page.click("#close")
    page.click("#generate")
    assert page.input_value("#adminKey") == "" and not page.locator("#saved").inner_text()
    page.click("#close")
    calls, dialogs = [], []
    valid = True

    def respond(route):
        req = route.request
        if not valid or req.headers.get("authorization") != "Bearer local-test":
            route.fulfill(status=401)
        elif req.method == "POST":
            calls.append(req.url)
            if len(calls) == 1:
                route.fulfill(json=True)
            else:
                route.fulfill(status=400, body="reload refused")
        else:
            route.fulfill(json={"agents": {}, "calls": 0, "inflight": 0, "failed": 0})

    def dialog_seen(dialog):
        dialogs.append(dialog.message)
        dialog.dismiss()

    page.route("**/api**", respond)
    page.on("dialog", dialog_seen)
    page.fill("#key", "local-test")
    page.click("#login button")
    page.locator("#console").wait_for()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.reload()
    page.locator("#actions #generate").wait_for()
    page.click("#reload")
    page.get_by_text("配置已重新加载").wait_for()
    page.click("#reload")
    page.get_by_text("配置未通过校验", exact=False).wait_for()
    assert not dialogs and calls == ["http://127.0.0.1/api/config/reload"] * 2
    page.click("#logout")
    page.reload()
    page.locator("#access #generate").wait_for()
    assert not page.evaluate("sessionStorage.length || localStorage.length")
    page.fill("#key", "local-test")
    page.click("#login button")
    page.locator("#console").wait_for()
    valid = False
    page.click("#refresh")
    page.locator("#loginError:not(:empty)").wait_for()
    assert not page.evaluate("sessionStorage.length || localStorage.length")
    page.remove_listener("dialog", dialog_seen)
    page.unroute("**/api**", respond)
    page.set_viewport_size({"width": 1280, "height": 800})
    page.reload()
    print("Session, reload and multi-service generator passed")


def check_control(page):
    calls = []
    held = []
    hold = False
    fail_batch = False
    syncing = True
    # HTTP status, success flag and actual per-service states must agree.
    invalid = {
        "g": (200, True, {"g": "rejected"}),
        "h": (502, False, {"h": "unknown", "extra": "not_sent"}),
        "i": (200, False, {"i": "not_sent"}),
        "j": (502, True, {"j": "accepted"}),
        "k": (502, "false", {"k": "rejected"}),
        "l": (502, False, {"l": "accepted"}),
        "m": (502, False, {"other": "rejected"}),
    }

    def respond(route):
        path = route.request.url.split("/api", 1)[1]
        if not path:
            route.fulfill(json={"agents": {"home": {"online": True, "syncing": syncing,
                                "services": {"b": {"Status": "online"}, "d": {"Status": "online"}}}}, "calls": 0,
                                "inflight": 0, "failed": 0})
            return
        calls.append(path)
        target = path.split("/")[-2]
        if fail_batch and path == "/agents/home/restart":
            route.abort()
        elif hold and target in ("b", "d"):
            held.append(route)
        elif path == "/agents/home/restart":
            states = {"a": "accepted", "b": "rejected", "c": "unknown", "d": "not_sent",
                      "e": "rejected", "f": "rejected"}
            states.update(dict.fromkeys(invalid, "rejected"))
            route.fulfill(status=502, json={"success": False, "action": "restart",
                          "results": {k: {"status": v} for k, v in states.items()}})
        elif target in invalid:
            status, success, states = invalid[target]
            route.fulfill(status=status, json={"success": success, "action": "restart",
                          "results": {k: {"status": v} for k, v in states.items()}})
        elif path.endswith("/d/restart"):
            route.abort()
        elif path.endswith("/e/restart"):
            route.fulfill(status=502, body="Bad Gateway")
        elif path.endswith("/f/restart"):
            route.fulfill(json={"action": "restart", "results": {}})
        else:
            route.fulfill(json={"success": True, "action": "restart",
                                "results": {"b": {"status": "accepted"}}})

    page.route("**/api**", respond)
    page.on("dialog", lambda dialog: dialog.accept())
    page.fill("#key", "local-test")
    page.click("#login button")
    page.get_by_text("正在同步", exact=True).wait_for()
    assert page.get_by_text("重启全部", exact=True).count() == 0
    syncing = False
    page.click("#refresh")
    page.get_by_text("重启全部", exact=True).click()
    rows = page.locator("#commands .item")
    rows.nth(3).wait_for()
    for i, status in enumerate(("已入队", "已拒绝", "结果未知", "未发送")):
        assert status in rows.nth(i).inner_text()
        assert rows.nth(i).locator("button").count() == int(i in (1, 3))
    rows.nth(1).locator("button").click()
    page.locator("#commands .item", has_text="home/b").get_by_text("已入队").wait_for()
    for service in ["d", "e", "f", *invalid]:
        row = page.locator("#commands .item", has_text="home/" + service)
        row.locator("button").click()
        row.get_by_text("结果未知", exact=False).wait_for()
        assert row.locator("button").count() == 0
        assert rows.count() == 6 + len(invalid)
    assert calls == ["/agents/home/restart"] + [
        f"/agents/home/servers/{name}/restart" for name in ["b", "d", "e", "f", *invalid]
    ]

    # A catalog command supersedes the batch retry even on malformed responses.
    batch = page.get_by_text("重启全部", exact=True)
    batch.click()
    b = page.locator("#commands .item", has_text="home/b")
    d = page.locator("#commands .item", has_text="home/d")
    b.get_by_text("重试重启", exact=True).wait_for()
    hold = True
    def restart(service):
        return page.locator("#body .item", has_text="/mcp/home/" + service).get_by_text("重启", exact=True)
    restart("b").click()
    assert b.locator("button").count() == 0
    assert restart("b").is_disabled() and batch.is_disabled()
    page.click("#refresh")
    assert restart("b").is_disabled()
    assert d.locator("button").is_enabled()
    restart("d").click()
    d.get_by_text("处理中", exact=True).wait_for()
    assert len(held) == 2
    held[1].fulfill(json={"success": True, "action": "restart",
                          "results": {"d": {"status": "accepted"}}})
    d.get_by_text("已入队").wait_for()
    held[0].fulfill(json={"success": True, "action": "restart",
                          "results": {"b": {"status": "rejected"}}})
    b.get_by_text("结果未知", exact=False).wait_for()
    assert b.locator("button").count() == 0
    assert "已入队" in d.inner_text()
    assert batch.is_enabled()

    # A later success for b must not clear d's unknown batch outcome.
    hold = False
    fail_batch = True
    batch.click()
    d.get_by_text("结果未知", exact=False).wait_for()
    assert d.locator("button").count() == 0
    restart("b").click()
    b.get_by_text("已入队").wait_for()
    page.click("#refresh")
    assert "结果未知" in d.inner_text()
    assert d.locator("button").count() == 0


def check_catalog(page):
    tools = [{"name": f"tool_{i}"} for i in range(1000)]
    tools[7].update(description="find this description", inputSchema={"required": ["needle"]})
    snapshot = {
        "agents": {
            "home": {"online": True, "services": {
                "demo": {"Tools": tools}, "extra": {"Tools": [{"name": "hello"}]}}},
            "office": {"online": True, "services": {"demo": {"Tools": [{"name": "tool_7"}]}}},
            "empty": {"online": False},
        },
        "aliases": {"home/demo/tool_7": "greet"},
        "calls": 0, "inflight": 0, "failed": 0,
    }

    def catalog(route):
        route.fulfill(json=snapshot)

    page.route("**/api", catalog)
    page.click("#refresh")
    page.get_by_text("/mcp/home/extra", exact=True).wait_for()
    page.get_by_role("button", name="工具目录").click()
    assert page.locator(".deviceNode").count() == 2
    assert page.locator(".serviceNode").count() == 3
    assert page.locator(".toolNode").count() == 0
    page.locator(".serviceNode > summary").nth(1).click()
    page.get_by_text("hello", exact=True).wait_for()
    # Search before the browser dispatches the asynchronous details toggle event.
    page.evaluate("""() => {
        document.querySelectorAll('.deviceNode > summary')[1].click()
        const search = document.getElementById('search')
        search.value = 'GREET'
        search.dispatchEvent(new Event('input'))
    }""")
    for term in ("GREET", "home/demo/tool_777 ", "find this description", "needle"):
        page.fill("#search", term)
        assert page.locator(".deviceNode").count() == 1
        assert page.locator(".toolNode:visible").count() == 1
    page.click(".toolNode summary")
    page.locator(".toolNode pre").wait_for()
    assert "needle" in page.inner_text(".toolNode pre")
    page.fill("#search", "no-such-tool")
    page.get_by_text("没有匹配的工具").wait_for()
    page.fill("#search", "")
    page.get_by_text("hello", exact=True).wait_for()
    assert page.locator(".deviceNode[open]").count() == 1
    assert page.locator(".serviceNode[open]").count() == 1
    page.click("#refresh")
    page.get_by_text("hello", exact=True).wait_for()
    page.get_by_text("全部展开", exact=True).click()
    page.locator(".toolNode").nth(1001).wait_for()
    assert not page.locator(".toolNode pre").count()
    page.get_by_text("全部收起", exact=True).click()
    assert not page.locator(".catalog details[open]").count()
    page.set_viewport_size({"width": 390, "height": 844})
    page.fill("#search", "office")
    assert page.locator(".toolNode:visible").count() == 1
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.unroute("**/api", catalog)
    print("Catalog tree passed (1,002 tools)")


def check_edits(page, binary, directory):
    page.click("#generate")
    outputs = page.locator("#files textarea")
    for selector, value in [("#device", "office"), ("#tools", "ping"),
                            ("#transport", "sse"), ("#upstream", "https://用户@example.org")]:
        page.click("#build")
        assert outputs.count() == 2
        if selector == "#transport":
            page.select_option(selector, value)
        else:
            page.fill(selector, value)
        assert page.locator("#files").is_hidden(), selector
        assert page.locator("#files textarea, #files button").count() == 0
    page.click("#build")
    assert outputs.count() == 0
    page.fill("#upstream", "https://example.org/sse")
    page.click("#build")
    pair = validate_pair(outputs, binary, directory)
    assert "office/demo/ping" in pair["relay"]
    assert "https://example.org/sse" in pair["agent"]
    page.click("#close")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--url-parity", action="store_true", help="also compare generated URLs with the Go CLI")
    args = parser.parse_args()
    binary = args.binary.resolve()
    html = (Path(__file__).resolve().parents[1] / "admin.html").read_text(encoding="utf-8")
    chrome = os.environ.get("CHROME_BIN") or shutil.which("chromium") or shutil.which("google-chrome")
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=chrome)
        page = browser.new_page()
        page.set_default_timeout(5000)
        page.route("**/*", lambda route: route.abort())
        page.route("http://127.0.0.1/", lambda route: route.fulfill(content_type="text/html", body=html))
        for ext in ("js", "css"):
            asset = Path(__file__).resolve().parents[1] / "web" / "dist" / ("center." + ext)
            page.route("http://127.0.0.1/center." + ext, lambda route, request, path=asset: route.fulfill(path=path))
        page.goto("http://127.0.0.1/")
        check_session_and_builder(page, binary, Path(tmp))
        if args.url_parity:
            check_url_parity(page, binary, Path(tmp))
        check_generator(page, binary, Path(tmp))
        check_control(page)
        check_edits(page, binary, Path(tmp))
        check_catalog(page)
        browser.close()
        print("Console tests passed")
