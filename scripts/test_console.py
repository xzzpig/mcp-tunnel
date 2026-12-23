"""Exercise the local generator and per-service retries with Chromium and Playwright."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from playwright.sync_api import sync_playwright


def check_generator(page, binary, directory):
    messages = []

    def dismiss(dialog):
        messages.append(dialog.message)
        dialog.dismiss()

    page.on("dialog", dismiss)
    page.click("#generate")
    for suffix in ("?", "#", "?a=1", "#part"):
        page.fill("#relayURL", "https://gateway.example.org" + suffix)
        page.click("#draft button")
        assert messages.pop() == "网关地址不能包含查询参数或片段"
        assert page.locator("#files").is_hidden()
    for url in ("https:gateway.example.org", "https://example.org/a%ZZ",
                "http://127.1", "https://example.org:", "https://example.org:65536",
                "https://example.org:0", "https://example.org/a b", "https://@gateway.example.org"):
        page.fill("#relayURL", url)
        page.click("#draft button")
        assert page.locator("#files").is_hidden(), url
    page.remove_listener("dialog", dismiss)
    for url in ("https://gateway.example.org", "https://gateway.example.org/a%3Fb",
                "https://gateway.example.org/a%23b", "http://LOCALHOST:3000",
                "http://[::1]:3000"):
        page.fill("#relayURL", url)
        page.click("#draft button")
        fields = page.locator("#files textarea")
        assert fields.count() == 2
        for i, role in enumerate(("relay", "agent")):
            config = directory / (role + ".yaml")
            contents = fields.nth(i).input_value()
            if role == "agent":
                assert json.dumps(url.replace("LOCALHOST", "localhost")) in contents
            config.write_text(contents, encoding="utf-8")
            subprocess.run([binary, "validate", "-mode", role, "-config", config], check=True)
    page.click("#close")


def check_control(page):
    calls = []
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
            route.fulfill(json={"agents": {"home": {"online": True, "syncing": syncing}}, "calls": 0,
                                "inflight": 0, "failed": 0})
            return
        calls.append(path)
        target = path.split("/")[-2]
        if path == "/agents/home/restart":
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


if __name__ == "__main__":
    binary = Path(sys.argv[1]).resolve()
    html = (Path(__file__).resolve().parents[1] / "admin.html").read_text(encoding="utf-8")
    chrome = os.environ.get("CHROME_BIN") or shutil.which("chromium") or shutil.which("google-chrome")
    with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=chrome)
        page = browser.new_page()
        page.set_default_timeout(5000)
        page.route("**/*", lambda route: route.abort())
        page.route("http://127.0.0.1/", lambda route: route.fulfill(content_type="text/html", body=html))
        page.goto("http://127.0.0.1/")
        check_generator(page, binary, Path(tmp))
        check_control(page)
        browser.close()
        print("Console tests passed")
