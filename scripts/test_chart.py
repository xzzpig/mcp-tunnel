"""Render both Helm configuration sources and validate the actual Secret with Relay."""
import base64
import json
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile

import yaml


def render(values, error=None):
    result = subprocess.run(
        ["helm", "template", "test", "deploy/chart", "-f", "-"],
        input=json.dumps(values), text=True, capture_output=True,
    )
    if error:
        assert result.returncode and error in result.stderr, result.stderr
        return
    assert not result.returncode, result.stderr
    return {doc["kind"]: doc for doc in yaml.safe_load_all(result.stdout)}


def relay(docs):
    data = base64.b64decode(docs["Secret"]["data"]["relay.yaml"])
    with tempfile.NamedTemporaryFile() as f:
        f.write(data)
        f.flush()
        subprocess.run([sys.argv[1], "validate", "-mode", "relay", "-config", f.name], check=True)
    return yaml.safe_load(data)


example = Path("deploy/chart/values.example.yaml").read_text()
for key in ("ADMIN_KEY", "DEVICE_KEY", "CLIENT_KEY"):
    example = example.replace(key, secrets.token_hex(32))
values = yaml.safe_load(example)
docs = render(values)
assert set(docs) == {"Secret", "Deployment", "Service"}
assert relay(docs) == values["config"]
assert docs["Secret"]["metadata"]["name"] == "test-relay"
pod = docs["Deployment"]["spec"]["template"]
assert pod["spec"]["volumes"][0]["secret"]["secretName"] == "test-relay"
assert pod["spec"]["containers"][0]["volumeMounts"] == [
    {"name": "config", "mountPath": "/config", "readOnly": True}
]
del values["config"]["listen"]
values["config"]["admin"] = secrets.token_hex(32)
updated = render(values)
assert relay(updated) == dict(values["config"], listen="0.0.0.0:3000")
assert updated["Deployment"]["spec"]["template"] == pod

external = {
    "existingSecret": "external",
    "service": {"port": 8080},
    "ingress": {"enabled": True, "host": "mcp.example.com", "className": "traefik",
                "annotations": {"example.com/key": "value"}, "tlsSecret": "cert"},
    "image": {"repository": "private/relay", "tag": "test", "pullPolicy": "IfNotPresent"},
    "imagePullSecrets": [{"name": "registry"}],
    "nodeSelector": {"pool": "apps"},
    "tolerations": [{"key": "dedicated", "operator": "Exists"}],
    "affinity": {"nodeAffinity": {}},
}
docs = render(external)
assert set(docs) == {"Ingress", "Deployment", "Service"}
spec = docs["Deployment"]["spec"]["template"]["spec"]
assert spec["volumes"][0]["secret"]["secretName"] == "external"
assert spec["containers"][0]["image"] == "private/relay:test"
assert spec["containers"][0]["imagePullPolicy"] == "IfNotPresent"
for key in ("imagePullSecrets", "nodeSelector", "tolerations", "affinity"):
    assert spec[key] == external[key]
assert docs["Service"]["spec"]["ports"] == [{"port": 8080, "targetPort": 3000}]
ingress = docs["Ingress"]
assert ingress["metadata"]["annotations"] == external["ingress"]["annotations"]
assert ingress["spec"]["ingressClassName"] == "traefik"
assert ingress["spec"]["tls"][0]["secretName"] == "cert"
paths = ingress["spec"]["rules"][0]["http"]["paths"]
assert [p["path"] for p in paths] == ["/mcp", "/ws", "/.well-known"]
assert all(p["backend"]["service"]["port"]["number"] == 8080 for p in paths)

render({}, "exactly one")
render(dict(values, existingSecret="external"), "exactly one")
render({"config": {"agents": {}}}, "config.admin")
render({"config": {"admin": "short"}}, "config.admin")
render({"config": {"listen": "127.0.0.1:3000"}}, "config.listen")
render(dict(external, service={"port": 0}), "service.port")
render(dict(external, ingress={"enabled": True}), "ingress.host")
