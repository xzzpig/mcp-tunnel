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
            page.click("#draft button")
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
            page.click("#draft button")
            assert page.locator("#files textarea").count() == 0
            page.fill("#args", '["hello world","--json"]')
        else:
            page.fill("#prefix", "work-")
        page.click("#draft button")
        pair = validate_pair(page.locator("#files textarea"), binary, directory)
        if mode == "stdio":
            assert 'args: ["hello world","--json"]' in pair["agent"]
        else:
            assert 'only: ["demo"]' in pair["agent"]
            assert 'home/work-demo/hello' in pair["relay"]
        page.click("#close")
    page.remove_listener("dialog", dismiss)
    print(f"URL matrix passed ({len(cases)} cases x 3 modes)")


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


def check_edits(page, binary, directory):
    page.click("#generate")
    outputs = page.locator("#files textarea")
    for selector, value in [("#device", "office"), ("#tools", "ping"),
                            ("#transport", "sse"), ("#upstream", "https://用户@example.org")]:
        page.click("#draft button")
        assert outputs.count() == 2
        if selector == "#transport":
            page.select_option(selector, value)
        else:
            page.fill(selector, value)
        assert page.locator("#files").is_hidden(), selector
        assert page.locator("#files textarea, #files button").count() == 0
    page.click("#draft button")
    assert outputs.count() == 0
    page.fill("#upstream", "https://example.org/sse")
    page.click("#draft button")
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
        page.goto("http://127.0.0.1/")
        if args.url_parity:
            check_url_parity(page, binary, Path(tmp))
        check_generator(page, binary, Path(tmp))
        check_control(page)
        check_edits(page, binary, Path(tmp))
        browser.close()
        print("Console tests passed")
