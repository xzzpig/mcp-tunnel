"""Browser checks against the embedded, read-only Relay. Validate exported files with Go."""
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile

from playwright.sync_api import sync_playwright
import yaml

binary = Path(sys.argv[1]).resolve()


def validate(name, text):
    path = root / name
    path.write_text(text)
    subprocess.run([binary, "validate", "-mode", name.split(".")[0], "-config", path],
                   check=True, stdout=subprocess.DEVNULL)
    return yaml.safe_load(text)


def test(p):
    errors, writes = [], []
    p.on("pageerror", lambda err: errors.append(str(err)))
    p.on("request", lambda req: writes.append(req.method) if req.method != "GET" or not req.url.startswith(url + "/") else None)
    p.set_default_timeout(4000)

    def task(t):
        p.click(f'[data-task="{t}"]')

    def artifact(name):
        if not p.locator(".preview pre").count():
            p.get_by_text("查看明文", exact=True).click()
        return p.locator(f'pre[data-file="{name}"]').text_content()

    def load(kind, config):
        p.get_by_text("导入配置", exact=True).click()
        p.select_option(".import select", kind)
        p.fill(".import textarea", yaml.safe_dump(config))
        p.get_by_text("载入本地草稿").click()

    p.goto(url)
    p.click("#offlineCenter")
    center = p.locator("#center")
    assert p.locator("#offlineCenter").inner_text().strip() == "配置中心"
    assert p.input_value("#gatewayMode") == "true"
    assert not center.locator(".artifact").count()
    assert center.get_by_label("Relay 地址").input_value() == url
    center.get_by_label("服务名", exact=True).fill("demo")
    center.get_by_label("服务地址").fill("https://example.org/mcp")
    center.get_by_label("资源", exact=True).check()
    center.get_by_text("添加请求头").click()
    p.fill('[aria-label="请求头1"]', "X-Test")
    p.fill('[aria-label="请求头值1"]', "ok")
    relay = validate("relay.yaml", artifact("relay.yaml"))
    assert len({relay["admin"], relay["agents"]["home"], relay["clients"]["assistant"]["token"]}) == 3
    center.get_by_text("管理、设备和客户端密钥", exact=True).click()
    for role, char in [("管理", "a"), ("设备", "b"), ("客户端", "b")]:
        center.get_by_label(role + "密钥", exact=True).fill(char * 32)
    assert "不能重复" in p.inner_text(".preview") and not p.locator(".artifact").count()
    center.get_by_label("客户端密钥", exact=True).fill("c"*32)
    center.get_by_role("button", name="＋ 添加服务").click()
    second = center.locator(".branch").filter(has_text="服务 2")
    second.get_by_label("服务名", exact=True).fill("demo")
    assert "重名" in p.inner_text(".preview")
    second.get_by_label("服务名", exact=True).fill("office")
    second.get_by_label("接入方式").select_option("stdio")
    second.get_by_label("命令", exact=True).fill("example")
    assert second.get_by_label("启动方式").input_value() == "lazy"
    second.get_by_label("启动方式").select_option("manual")
    second.get_by_label("空闲回收时间").fill("-1m")
    assert not center.locator(".artifact").count()
    second.get_by_label("空闲回收时间").fill("5m")
    second.get_by_text("添加参数").click()
    second.get_by_label("参数1").fill("hello world")
    second.get_by_text("添加环境变量").click()
    second.get_by_label("环境变量1").fill("MODE")
    second.get_by_label("环境变量值1").fill("local")
    second.get_by_label("提示词", exact=True).check()
    center.get_by_role("button", name="＋ 添加服务").click()
    third = center.locator(".branch").filter(has_text="服务 3")
    third.get_by_label("接入方式").select_option("include")
    third.get_by_label("服务名", exact=True).fill("_demo")
    third.get_by_label("服务名前缀").fill("work")
    third.get_by_label("允许的工具").fill("hello,hello")
    (root / ".mcp.json").write_text(json.dumps({"mcpServers": {"_demo": {"command": "example"}}}))
    relay = validate("relay.yaml", artifact("relay.yaml"))
    agent = validate("agent.yaml", artifact("agent.yaml"))
    client = json.loads(artifact(".mcp.json"))["mcpServers"]["home"]
    assert relay["clients"]["assistant"]["allow"] == ["home/demo/@resources", "home/office/@prompts",
                                                        "home/work_demo/hello"]
    assert relay["admin"] == "a"*32 and agent["token"] == relay["agents"]["home"] == "b"*32
    assert relay["clients"]["assistant"]["token"] == "c"*32
    assert client == {"type": "http", "url": url + "/mcp", "headers": {"Authorization": "Bearer " + "c"*32}}
    assert agent["mcpServers"]["office"]["tunnel"] == {"startup": "manual", "idleTimeout": "5m"}
    assert agent["mcpServers"]["demo"]["headers"] == {"X-Test": "ok"}
    assert agent["mcpServers"]["office"]["env"] == {"MODE": "local"}
    assert agent["mcpServers"]["office"]["args"] == ["hello world"]
    assert agent["include"] == [{"path": "./.mcp.json", "only": ["_demo"], "prefix": "work"}]
    assert "a"*32 not in artifact("agent.yaml") and "c"*32 not in artifact("agent.yaml")
    p.set_viewport_size({"width": 390, "height": 844})
    assert p.evaluate("document.documentElement.scrollWidth <= innerWidth")
    p.set_viewport_size({"width": 1280, "height": 800})
    p.select_option("#gatewayMode", "false")
    p.wait_for_selector("#setting")
    p.select_option("#gatewayMode", "true")
    assert validate("relay.yaml", artifact("relay.yaml")) == relay
    p.fill("#newDevice", "office")
    assert not p.locator(".preview pre").count()
    assert "office" in validate("relay.yaml", artifact("relay.yaml"))["agents"]
    load("relay", relay)
    assert not p.locator("#gatewayMode").count()
    p.wait_for_selector("#setting")
    p.get_by_text("返回登录").click()
    p.click("#offlineCenter")
    assert not center.locator(".artifact").count()
    task("device")
    p.fill("#newDevice", "laptop")
    commands = p.locator("#center .panel").filter(has_text="接入检查").last
    for command in ("./mcp-tunnel-agent validate -config agent.yaml", "./mcp-tunnel-agent -config agent.yaml",
                    r".\mcp-tunnel-agent.exe -config agent.yaml", "mcp-tunnel agent -config agent.yaml",
                    "ghcr.io/xzzpig/mcp-tunnel:dev agent -config /config/agent.yaml"):
        assert command in commands.text_content(), command
    agent = validate("agent.yaml", artifact("agent.yaml"))
    patch = yaml.safe_load(artifact("relay.patch.yaml"))
    assert patch == {"agents": {"laptop": agent["token"]}}
    p.fill('input[placeholder="filesystem"]', "search")
    p.fill('input[placeholder^="http://127"]', "http://localhost:8010/mcp")
    p.get_by_text("添加请求头").click()
    p.fill('[aria-label="请求头1"]', "X-Example")
    p.fill('[aria-label="请求头值1"]', "hello")
    agent = validate("agent.yaml", artifact("agent.yaml"))
    assert agent["mcpServers"]["search"]["headers"]["X-Example"] == "hello"
    p.get_by_text("返回登录").click()
    p.fill("#key", config["admin"])
    p.click("#login button")
    p.click("#onlineCenter")
    p.fill("#policyName", "tester")
    p.select_option("#copyPolicy", "assistant")
    rules = yaml.safe_load(artifact("relay.patch.yaml"))["clients"]["tester"]
    assert rules["token"] != config["clients"]["assistant"]["token"]
    assert rules["allow"] == config["clients"]["assistant"]["allow"]
    assert json.loads(artifact(".mcp.json"))["mcpServers"]["tester"]["headers"]["Authorization"] == "Bearer " + rules["token"]
    assert "pathAuth" not in rules
    assert p.locator("#pathAuth").locator("..").inner_text().strip() == "启用路径认证"
    p.check("#pathAuth")
    assert "与 Bearer 共用同一令牌" in p.locator("#center").inner_text()
    assert "mcp-url.txt" not in p.locator(".preview").inner_text()
    p.get_by_label("网关地址").fill("https://gateway.example.org/")
    generated = yaml.safe_load(artifact("relay.patch.yaml"))["clients"]["tester"]
    assert generated["pathAuth"] is True and generated["token"] == rules["token"]
    assert artifact("mcp-url.txt") == "https://gateway.example.org/access/" + rules["token"] + "/mcp"
    assert rules["token"] not in p.locator(".changes").inner_text()
    with p.expect_download() as download:
        p.locator(".artifact").filter(has_text="mcp-url.txt").get_by_text("下载").click()
    assert download.value.suggested_filename == "mcp-url.txt"
    assert download.value.path().read_text() == artifact("mcp-url.txt")
    p.select_option("#editPolicy", "assistant")
    assert "token" not in yaml.safe_load(artifact("relay.patch.yaml"))["clients"]["assistant"]

    def catalog(route):
        snapshot = route.fetch().json()
        snapshot["agents"]["home"] = {"online": True, "services": {
            "demo": {"Status": "online", "Tools": [{"name": "hello"}, {"name": "other"}]}}}
        snapshot["agents"]["office"] = {"online": True, "services": {
            "demo": {"Status": "online", "Tools": [{"name": f"item{i}"} for i in range(1000)]},
            "empty": {"Status": "online", "Tools": []}}}
        snapshot["aliases"] = {"home/demo/other": "alternate"}
        route.fulfill(json=snapshot)

    p.route("**/api", catalog)
    p.get_by_text("同步目录").click()
    p.get_by_role("heading", name="客户端配置", exact=True).wait_for()
    access = p.locator('section[aria-label="访问权限"]')
    preview = p.locator('section[aria-label="在线工具预览"]')
    access.locator(".serviceNode").first.wait_for()
    assert access.locator(".deviceNode").count() == 2
    assert access.locator(".tool").count() == 0
    access.get_by_text("全部收起").click()
    search = access.get_by_role("searchbox")
    search.fill("alternate")
    assert access.locator(".tool").count() == 1
    access.get_by_text("切换当前 1 项").click()
    assert preview.locator("code").count() == 0
    preview.get_by_text("全部展开").click()
    assert len(preview.locator("code").all_text_contents()) == 2
    preview.get_by_role("searchbox").fill("alternate")
    assert preview.locator("code").inner_text().strip() == "home__demo__alternate"
    search.fill("")
    assert not access.locator(".serviceNode").count()
    access.locator(".deviceNode > summary").filter(has_text="home").click()
    access.locator(".serviceNode > summary").filter(has_text="demo").click()
    assert p.is_checked('[value="home/demo/other"]')
    p.check('[value="home/demo/@resources"]')
    assert "home/demo/alternate" not in artifact("relay.patch.yaml")
    assert "office/" not in artifact("relay.patch.yaml")
    assert "home/demo/*" not in artifact("relay.patch.yaml")
    assert "home/demo/other" in artifact("relay.patch.yaml")
    task("group")
    p.fill("#policyName", "dev")
    access.locator(".serviceNode > summary").first.click()
    p.check('[value="home/demo/*"]')
    preview.get_by_text("全部展开").click()
    p.select_option(".columns .stack .panel select", "assistant")
    assert [name.strip() for name in preview.locator("code").all_text_contents()] == ["home__demo__hello"]
    assert yaml.safe_load(artifact("relay.patch.yaml")) == {"groups": {"dev": ["home/demo/*"]}}
    task("client")
    assert p.is_checked('[value="home/demo/other"]')
    load("relay", config)
    p.select_option("#editPolicy", "assistant")
    access.locator(".serviceNode > summary").first.click()
    p.check('[value="home/demo/other"]')
    updated = validate("relay.yaml", artifact("relay.yaml"))
    assert updated["clients"]["assistant"]["token"] == config["clients"]["assistant"]["token"]
    assert updated["admin"] == config["admin"] and updated["agents"] == config["agents"]
    assert "home/demo/other" in updated["clients"]["assistant"]["allow"]
    p.check("#pathAuth")
    with_path = validate("relay.yaml", artifact("relay.yaml"))
    token = config["clients"]["assistant"]["token"]
    assert with_path["clients"]["assistant"]["token"] == token
    load("relay", with_path)
    p.select_option("#editPolicy", "assistant")
    assert p.is_checked("#pathAuth")
    p.uncheck("#pathAuth")
    revoked = validate("relay.yaml", artifact("relay.yaml"))["clients"]["assistant"]
    assert revoked["pathAuth"] is False and revoked["token"] == token
    task("gateway")
    assert not p.locator("#gatewayMode").count()
    p.fill('input[list="toolPaths"]', "home/demo/hello")
    p.get_by_label("对外别名").fill("greet")
    assert validate("relay.yaml", artifact("relay.yaml"))["aliases"] == {"home/demo/hello": "greet"}
    task("connect")
    for fmt, name in (("VS Code", "mcp.json"), ("Cursor", ".mcp.json"), ("Codex", "config.toml")):
        p.locator("#connectFormat").select_option(fmt)
        text = artifact(name)
        assert "MCP_TUNNEL_TOKEN" in text and config["clients"]["assistant"]["token"] not in text
    p.locator("#connectFormat").select_option("ChatGPT")
    p.locator(".columns select").first.select_option("/home/demo")
    p.locator("#center").get_by_label("客户端密钥").fill(token)
    assert token not in p.locator(".preview").inner_text()
    assert artifact("mcp-url.txt") == "https://gateway.example.org/access/" + token + "/mcp/home/demo"
    for fmt, name in [("Codex", "config.toml"), ("VS Code", "mcp.json"), ("Claude Code", ".mcp.json")]:
        p.select_option("#connectFormat", fmt)
        p.select_option("#connectAuth", "true")
        text = artifact(name)
        assert "/access/" + token + "/mcp/home/demo" in text
        assert "Authorization" not in text and "bearer_token_env_var" not in text
    load("agent", agent)
    p.get_by_text("导入 .mcp.json", exact=True).click()
    source = {"mcpServers": {"local": {"command": "demo"}, "ignore": {"command": "other"}}}
    (root / ".mcp.json").write_text(json.dumps(source))
    p.fill(".branch textarea", json.dumps(source))
    p.check('[value="local"]')
    imported = validate("agent.yaml", artifact("agent.yaml"))
    assert imported["include"][0]["only"] == ["local"]
    assert imported["mcpServers"] == agent["mcpServers"]
    p.locator(".branch .check", has_text="引用 Agent").locator("input").uncheck()
    imported = validate("agent.yaml", artifact("agent.yaml"))
    assert set(imported["mcpServers"]) == {"search", "local"}
    p.set_viewport_size({"width": 390, "height": 844})
    for view in ["device", "service", "client", "group", "gateway", "connect"]:
        task(view)
        assert p.evaluate("document.documentElement.scrollWidth <= innerWidth"), view
    assert not errors and not writes, (errors, writes)
    assert p.evaluate("Object.keys(sessionStorage)") == ["mcp-tunnel.admin"]
    p.get_by_text("返回管理台").click()
    assert not p.locator("#center").inner_text()


with tempfile.TemporaryDirectory() as tmp, sync_playwright() as pw:
    root = Path(tmp)
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        listen = "127.0.0.1:" + str(s.getsockname()[1])
    url = "http://" + listen
    config = {"listen": listen, "admin": secrets.token_hex(32), "agents": {"home": secrets.token_hex(32)},
              "clients": {"assistant": {"token": secrets.token_hex(32), "allow": ["home/demo/hello"]}}}
    original = root / "original.json"
    original.write_text(json.dumps(config))
    process = subprocess.Popen([binary, "relay", "-config", original])
    try:
        chrome = os.environ.get("CHROME_BIN") or shutil.which("chromium") or shutil.which("google-chrome")
        browser = pw.chromium.launch(executable_path=chrome)
        test(browser.new_page())
        browser.close()
        assert original.read_text() == json.dumps(config)
        print("Configuration center passed")
    finally:
        process.terminate()
        process.wait()
