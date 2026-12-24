"""Render both Helm configuration sources and validate the actual Secret with Relay."""
import base64
import json
import os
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


def relay(docs, **env):
    data = base64.b64decode(docs["Secret"]["data"]["relay.yaml"])
    with tempfile.NamedTemporaryFile() as f:
        f.write(data)
        f.flush()
        subprocess.run([sys.argv[1], "validate", "-mode", "relay", "-config", f.name], check=True, env=dict(os.environ, **env))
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
client = values["config"]["clients"]["assistant"]
client["pathAuth"] = "true"
render(values, "pathAuth")
for enabled in (True, False):
    client["pathAuth"] = enabled
    assert relay(render(values)) == values["config"]
del values["config"]["listen"]
values["config"]["admin"] = secrets.token_hex(32)
updated = render(values)
assert relay(updated) == dict(values["config"], listen="0.0.0.0:3000")
assert updated["Deployment"]["spec"]["template"] == pod

external = {
    "existingSecret": "external",
    "service": {"port": 8080},
    "ingress": {
        "enabled": True, "className": "traefik",
        "labels": {"team": "platform"}, "annotations": {"example.com/key": "value"},
        "hosts": [
            {"host": "mcp.example.com"},
            {"host": "tools.example.com", "paths": [
                {"path": "/mcp/home"}, {"path": "/ws", "pathType": "Exact"},
            ]},
        ],
        "tls": [
            {"hosts": ["mcp.example.com"], "secretName": "cert"},
            {"hosts": ["tools.example.com"], "secretName": "tools-cert"},
        ],
    },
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
assert ingress["metadata"]["labels"]["team"] == "platform"
assert ingress["spec"]["tls"] == external["ingress"]["tls"]
rules = ingress["spec"]["rules"]
assert [rule["host"] for rule in rules] == ["mcp.example.com", "tools.example.com"]
custom = rules[1]["http"]["paths"]
assert [(p["path"], p["pathType"]) for p in custom] == [("/mcp/home", "Prefix"), ("/ws", "Exact")]
paths = rules[0]["http"]["paths"]
assert [(p["path"], p["pathType"]) for p in paths] == [("/", "Prefix")]
for manifest in (render(dict(values, ingress=dict(values["ingress"], enabled=True)))["Ingress"],
                 next(d for d in yaml.safe_load_all(Path("deploy/k3s.yaml").read_text()) if d["kind"] == "Ingress")):
    routes = manifest["spec"]["rules"][0]["http"]["paths"]
    assert [(p["path"], p["pathType"]) for p in routes] == [("/", "Prefix")]
restricted = ["/mcp", "/ws", "/.well-known"]
limited = {"enabled": True, "hosts": [{"host": "mcp.example.com", "paths": [{"path": p} for p in restricted]}]}
routes = render(dict(external, ingress=limited))["Ingress"]["spec"]["rules"][0]["http"]["paths"]
assert [p["path"] for p in routes] == restricted
assert all(p["backend"]["service"]["port"]["number"] == 8080 for p in paths + custom)

render({}, "exactly one")
render(dict(values, existingSecret="external"), "exactly one")
render({"config": {"agents": {}}}, "config.admin")
render({"config": {"admin": "short"}}, "config.admin")
render({"config": {"listen": "127.0.0.1:3000"}}, "config.listen")
render(dict(external, service={"port": 0}), "service.port")
plain = {"enabled": True, "hosts": [{"host": "mcp.example.com"}]}
assert "tls" not in render(dict(external, ingress=plain))["Ingress"]["spec"]
render(dict(external, ingress={"enabled": True}), "ingress.hosts")
for bad in ([], [{"path": "mcp"}], [{"path": "/mcp", "pathType": "Invalid"}]):
    invalid = {"enabled": True, "hosts": [{"host": "mcp.example.com", "paths": bad}]}
    render(dict(external, ingress=invalid), "paths")

custom = render(dict(external, nameOverride="gateway", fullnameOverride="relay",
                     podLabels={"team": "ops", "app": "wrong"}, podAnnotations={"test": "ok"},
                     service={"type": "NodePort", "nodePort": 32000, "externalTrafficPolicy": "Local",
                              "labels": {"team": "ops"}, "annotations": {"test": "ok"}}))
for doc in custom.values():
    assert doc["metadata"]["name"] == "relay"
    assert doc["metadata"]["labels"]["app.kubernetes.io/name"] == "gateway"
dep = custom["Deployment"]["spec"]
svc = custom["Service"]
assert svc["spec"]["selector"] == dep["selector"]["matchLabels"] == {"app": "test"}
assert dep["template"]["metadata"]["labels"]["app"] == "test"
for meta in (dep["template"]["metadata"], svc["metadata"]):
    assert meta["labels"]["team"] == "ops" and meta["annotations"]["test"] == "ok"
assert svc["spec"]["ports"][0]["nodePort"] == 32000
assert svc["spec"]["externalTrafficPolicy"] == "Local"
assert custom["Ingress"]["spec"]["rules"][0]["http"]["paths"][0]["backend"]["service"]["name"] == "relay"
lb = {"type": "LoadBalancer", "loadBalancerSourceRanges": ["10.0.0.0/8"]}
assert render(dict(external, service=lb))["Service"]["spec"]["loadBalancerSourceRanges"] == lb["loadBalancerSourceRanges"]
for override, error in [
    ({"image": {"pullPolcy": "Never"}}, "pullPolcy"),
    ({"service": {"port": None}}, "port"),
    ({"service": {"nodePort": 32000}}, "nodePort"),
    ({"imagePullSecrets": ["registry"]}, "imagePullSecrets"),
    ({"nodeSelector": {"gpu": True}}, "nodeSelector"),
]:
    render(dict(external, **override), error)
for bad, key in [
    ({"groups": {"team": "single"}}, "groups"),
    ({"clients": {"cli": {"token": secrets.token_hex(32), "allow": "single"}}}, "allow"),
    ({"aliases": {"name": 1}}, "aliases"),
    ({"oidc": {"users": {"someone": "single"}}}, "users"),
]:
    render({"config": dict(bad, admin=secrets.token_hex(32))}, key)

assert pod["spec"]["automountServiceAccountToken"] is False
assert pod["spec"]["securityContext"]["runAsNonRoot"] is True
container = pod["spec"]["containers"][0]
assert container["securityContext"]["readOnlyRootFilesystem"] is True
assert container["securityContext"]["capabilities"]["drop"] == ["ALL"]
assert container["ports"] == [{"name": "http", "containerPort": 3000}]
assert container["livenessProbe"]["httpGet"] == {"path": "/healthz", "port": "http"}
assert container["readinessProbe"]["httpGet"] == {"path": "/readyz", "port": "http"}

runtime = {
    "config": {"admin": "${ADMIN_KEY}"},
    "serviceAccount": {"create": True, "annotations": {"example.com/role": "relay"}},
    "extraEnv": [{"name": "ADMIN_KEY", "valueFrom": {"secretKeyRef": {"name": "keys", "key": "admin"}}}],
    "extraEnvFrom": [{"secretRef": {"name": "devices"}}],
    "podSecurityContext": {"runAsGroup": 65532},
    "securityContext": {"runAsNonRoot": True},
    "livenessProbe": {"timeoutSeconds": 5},
    "readinessProbe": None,
}
docs = render(runtime)
assert relay(docs, ADMIN_KEY=secrets.token_hex(32))["admin"] == "${ADMIN_KEY}"
sa = docs["ServiceAccount"]["metadata"]
assert sa["annotations"] == runtime["serviceAccount"]["annotations"]
spec = docs["Deployment"]["spec"]["template"]["spec"]
assert spec["serviceAccountName"] == sa["name"] == "test"
assert spec["securityContext"]["runAsGroup"] == 65532
container = spec["containers"][0]
assert container["securityContext"]["runAsNonRoot"] is True
assert container["env"] == runtime["extraEnv"] and container["envFrom"] == runtime["extraEnvFrom"]
assert container["livenessProbe"]["timeoutSeconds"] == 5 and "readinessProbe" not in container

docs = render(dict(external, existingSecretKey="other.yaml", serviceAccount={"name": "existing"}))
assert "ServiceAccount" not in docs
spec = docs["Deployment"]["spec"]["template"]["spec"]
assert spec["serviceAccountName"] == "existing"
assert spec["volumes"][0]["secret"]["items"] == [{"key": "other.yaml", "path": "relay.yaml"}]
render(dict(external, existingSecretKey="bad/path"), "existingSecretKey")
