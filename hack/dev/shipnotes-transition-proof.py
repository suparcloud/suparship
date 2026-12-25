#!/usr/bin/env python3
"""Fingerprint the local Shipnotes demo without printing configuration or secrets."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile


def run(*args):
    return subprocess.check_output(args)


def fingerprint(data):
    return hashlib.sha256(data).hexdigest()


def canonical(data):
    return json.dumps(data, sort_keys=True).encode()


def snapshot(repo, east):
    hub = ["kubectl", "--context", "kind-suparship-dev"]
    remote = ["kubectl", "--kubeconfig", east]
    if run(*remote, "get", "nodes", "-o", "name").strip() != b"node/shipnotes-east-control-plane":
        raise ValueError("expected the Shipnotes Kind cluster")
    result = {}
    for cluster, client, env in [
        ("staging-cluster", hub, "staging"),
        ("shipnotes-east", remote, "staging"),
        ("prod-cluster", hub, "prod"),
    ]:
        ns = "shipnotes-" + env
        objects = json.loads(run(*client, "-n", ns, "get", "deploy,svc,pvc,secret,cm", "-o", "json"))
        for obj in objects["items"]:
            meta = obj["metadata"]
            key = "/".join([cluster, obj["kind"], meta["name"]])
            if obj["kind"] == "Deployment" and obj["status"].get("readyReplicas", 0) != obj["spec"]["replicas"]:
                raise ValueError("deployment not ready " + key)
            result[key] = [meta["uid"], fingerprint(canonical(obj.get("spec", obj.get("data"))))]
        prefix = "demo-shipnotes-" + cluster
        names = run(*hub, "-n", "argocd", "get", "applications.argoproj.io", "-o", "name").decode().splitlines()
        deployed = {name.split("/")[-1] for name in names}
        native = "shipnotes-" + cluster
        dedicated = native + "-api" in deployed
        if dedicated and any(prefix + suffix in deployed for suffix in ("", "-frontend", "-db", "-api")):
            raise ValueError("duplicate project identities " + cluster)
        isolated = dedicated or prefix + "-api" in deployed
        if isolated and prefix in deployed:
            raise ValueError("overlapping Application owners " + cluster)
        for suffix in (["-api", "-frontend"] if isolated else [""]) + ["-db", "-platform"]:
            name = (native if dedicated and suffix != "-platform" else prefix) + suffix
            app = json.loads(run(*hub, "-n", "argocd", "get", "applications.argoproj.io", name, "-o", "json"))
            if dedicated and suffix != "-platform" and app["spec"]["project"] != "shipnotes":
                raise ValueError("unexpected AppProject " + name)
            status = app["status"]
            if status["sync"]["status"] != "Synced" or status["health"]["status"] != "Healthy":
                raise ValueError("Argo application not ready " + name)
            result[name] = [app["metadata"]["uid"], fingerprint(canonical(app["spec"]))]
            if suffix == "-platform":
                continue
            sources = app["spec"]["sources"]
            revisions = status["sync"]["revisions"]
            if len(set(revisions)) != 1 or len(revisions) != len(sources):
                raise ValueError("mixed revisions " + name)
            with tempfile.TemporaryDirectory() as tmp:
                archive = run("git", "-C", repo, "archive", revisions[0], "gitops-output")
                subprocess.run(["tar", "-xf", "-", "-C", tmp], input=archive, check=True)
                for source in sources:
                    if "helm" not in source:
                        continue
                    helm = source["helm"]
                    if set(helm) != {"valueFiles", "releaseName"}:
                        raise ValueError("unsupported Helm settings " + name)
                    args = ["helm", "template", helm["releaseName"], Path(tmp, source["path"]), "-n", ns]
                    for values in helm["valueFiles"]:
                        args.extend(["-f", Path(tmp, values.removeprefix("$appvalues/"))])
                    if suffix in ("-api", "-frontend") and (len(sources) != 2 or helm["releaseName"] != "shipnotes" + suffix):
                        raise ValueError("unexpected service owner " + name)
                    owner = prefix if suffix in ("-api", "-frontend") else prefix + suffix
                    result[owner + "/" + helm["releaseName"]] = fingerprint(run(*args))
    if sum("/shipnotes-" in key and key.startswith("demo-") for key in result) != 9:
        raise ValueError("expected nine service renders")
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("repo", help="local GitOps clone containing both deployed commits")
    parser.add_argument("east", help="east Kind kubeconfig")
    args = parser.parse_args()
    print(json.dumps(snapshot(args.repo, args.east), sort_keys=True, indent=2))
