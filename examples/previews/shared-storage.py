#!/usr/bin/env python3
"""Render an administrator-owned PV and PVC. Never connect to a cluster."""
import argparse
import hashlib
import json
import re


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--namespace", required=True)
    parser.add_argument("--claim", required=True)
    parser.add_argument("--owner", required=True, help="source scope/app from Service Settings")
    parser.add_argument("--capacity", required=True, help="advertised capacity such as 10Gi")
    parser.add_argument("--writable", action="store_true", help="allow writes to shared test data")
    providers = parser.add_subparsers(dest="driver", required=True)
    nfs = providers.add_parser("nfs")
    nfs.add_argument("--server", required=True)
    nfs.add_argument("--export", required=True)
    efs = providers.add_parser("efs")
    efs.add_argument("--filesystem", required=True)
    efs.add_argument("--access-point", required=True, help="dedicated preview access point")
    azure = providers.add_parser("azure-files")
    azure.add_argument("--resource-group", required=True)
    azure.add_argument("--account", required=True)
    azure.add_argument("--share", required=True)
    azure.add_argument("--secret", required=True, help="existing SMB secret in the preview namespace")
    args = parser.parse_args()
    label = r"[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?"
    if not all(re.fullmatch(label, s) for s in [args.namespace, args.claim]):
        parser.error("use DNS labels for the preview namespace and claim")
    if not re.fullmatch(label + "/" + label, args.owner):
        parser.error("owner must be scope/app")
    if not re.fullmatch(r"[1-9][0-9]*(?:Mi|Gi|Ti)", args.capacity):
        parser.error("expected a positive Mi, Gi or Ti capacity")
    identity = f"{args.owner}/{args.namespace}/{args.claim}"
    suffix = hashlib.sha256(identity.encode()).hexdigest()[:24]
    name = "suparship-shared-" + suffix
    readonly = not args.writable
    pv = {
        "capacity": {"storage": args.capacity},
        "accessModes": ["ReadWriteMany"],
        "persistentVolumeReclaimPolicy": "Retain",
        "storageClassName": "",
        "claimRef": {"name": args.claim, "namespace": args.namespace},
    }
    if args.driver == "nfs":
        if not args.export.startswith("/") or ".." in args.export.split("/"):
            parser.error("use an absolute export path")
        pv["nfs"] = {"server": args.server, "path": args.export, "readOnly": readonly}
    elif args.driver == "efs":
        if not re.fullmatch("fs-[a-f0-9]+", args.filesystem) or not re.fullmatch("fsap-[a-f0-9]+", args.access_point):
            parser.error("invalid filesystem or access point ID")
        pv["mountOptions"] = ["tls"]
        pv["csi"] = {"driver": "efs.csi.aws.com", "readOnly": readonly,
                     "volumeHandle": f"{args.filesystem}::{args.access_point}"}
    else:
        if any("#" in s for s in (args.resource_group, args.account, args.share)):
            parser.error("invalid Azure Files handle")
        pv["csi"] = {
            "driver": "file.csi.azure.com", "readOnly": readonly,
            "volumeHandle": f"{args.resource_group}#{args.account}#{args.share}##{suffix}#{args.namespace}",
            "volumeAttributes": {"shareName": args.share, "protocol": "smb"},
            "nodeStageSecretRef": {"name": args.secret, "namespace": args.namespace},
        }
    annotations = {"suparship.io/preview-owner": args.owner,
                   "suparship.io/preview-access": "rw" if args.writable else "ro"}
    print(json.dumps({"apiVersion": "v1", "kind": "List", "items": [
        {"apiVersion": "v1", "kind": "PersistentVolume", "metadata": {"name": name}, "spec": pv},
        {"apiVersion": "v1", "kind": "PersistentVolumeClaim",
         "metadata": {"namespace": args.namespace, "name": args.claim, "annotations": annotations},
         "spec": {"volumeName": name, "storageClassName": "", "accessModes": ["ReadWriteMany"],
                  "resources": {"requests": {"storage": args.capacity}}}},
    ]}, indent=2))


if __name__ == "__main__":
    main()
