"""Drive a bounded, fail-closed review on a dedicated stack. No automatic Accept."""
import argparse
import base64
import json
from pathlib import Path
import os
import re
import subprocess
import sys
import tempfile
import time

if __package__:
    from .policy import Delivery, require, review, rework_request, sha, tree, verify
else:
    from policy import Delivery, require, review, rework_request, sha, tree, verify


def unpack(files, root, executables=()):
    require(type(files) is dict and 0 < len(files) <= 2048, "invalid snapshot size")
    require(set(executables) <= files.keys(), "unknown executable")
    root.mkdir(mode=0o700)
    size = 0
    for name, value in files.items():
        require(name.isprintable() and len(name) <= 1024 and "\\" not in name
                and all(part.lower() not in ("", ".", "..", ".git") for part in name.split("/")), "invalid name")
        data = base64.b64decode(value, validate=True)
        size += len(data)
        require(size <= 16000000, "oversize snapshot")
        file = root / name
        file.parent.mkdir(parents=True, exist_ok=True)
        with file.open("xb") as out:
            out.write(data)
        file.chmod(0o700 if name in executables else 0o600)


def verify_preview(item, target, config):
    preview = item["preview"]
    require(preview["mode"] in ("build", "test"), "unknown preview")
    unpack(preview["files"], target, preview.get("executables", []))
    result = verify(target, config.verifier, preview["mode"], config.required,
                    expected=config.verifier_sha256, guards=getattr(config, "guards", None))
    # Do not forward verifier-only fields, service logs or local paths.
    return {k: result[k] for k in ("source", "mode", "status", "checks", "feedback", "seconds")
            if k in result}


def drive(exchange, config):
    output = config.output
    output.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(config.deadline > 0 and 1 <= config.max_checks <= 100, "invalid review limits")
    config.verifier_sha256 = getattr(config, "verifier_sha256", None) or sha(config.verifier.read_bytes())
    pin = dict(task=config.task, commit=config.commit, source=config.digest,
               verifier=config.verifier_sha256, required=sorted(config.required),
               max_checks=config.max_checks, one_rework=config.one_rework)
    guards = getattr(config, "guards", None)
    if guards:
        pin["guards"] = guards.binding()
    binding = output / "binding.json"
    if binding.exists():
        require(json.loads(binding.read_bytes()) == pin, "wrong evidence directory or policy")
    else:
        require(not any(output.iterdir()), "missing original binding")
        with binding.open("x") as out:
            json.dump(pin, out)
    limit = time.monotonic() + config.deadline
    attempts = sorted(output.glob("rework-*.json"))
    require(len(attempts) <= 1, "too many reworks")
    prior = json.loads(attempts[0].read_bytes()) if attempts else None
    last = None
    while time.monotonic() < limit:
        item = exchange({})
        require(item["task"] == config.task, "task changed")
        key = (item["state"], item["revision"], item["run"])
        if key != last:
            print("state", key, flush=True)
            last = key
        if prior:
            check_continuity(item, prior)
        else:
            require(not item.get("rework_target"), "reconcile existing rework before proceeding")
        if item["state"] in ("queued", "running"):
            if item.get("preview"):
                p = item["preview"]
                require(re.fullmatch("[a-f0-9]{32}", p["job"]), "bad preview id")
                target = output / ("preview-" + p["job"])
                log = target.with_suffix(".json")
                if log.exists():
                    saved = json.loads(log.read_bytes())
                    if guards:
                        guards.check_pins()
                        require(config.verifier.resolve() == config.verifier and
                                sha(config.verifier.read_bytes()) == config.verifier_sha256, "verifier changed")
                        with tempfile.TemporaryDirectory() as temp:
                            copy = Path(temp) / "preview"
                            unpack(p["files"], copy, p.get("executables", []))
                            require(tree(copy) == saved["result"]["source"], "preview source changed")
                    require(saved["run"] == item["run"] and saved["worker"] == item["worker"]
                            and saved["session"] == item["session"] and saved["job"] == p["job"]
                            and saved["result"]["mode"] == p["mode"]
                            and saved["result"]["source"] == tree(target),
                            "preview identity changed")
                else:
                    require(len(list(output.glob("preview-*.json"))) < config.max_checks, "check budget")
                    print("checking", p["mode"], p["job"], flush=True)
                    result = verify_preview(item, target, config)
                    saved = dict(run=item["run"], session=item["session"], worker=item["worker"],
                                 result=result, job=p["job"])
                    with log.open("x") as f:
                        json.dump(saved, f, ensure_ascii=False)
                reply = exchange(saved)
                require(reply.get("sent") is True, "missing preview acknowledgement")
                print("preview", saved["result"]["status"], "sent", True, flush=True)
            else:
                time.sleep(3)
            continue
        require(item["state"] == "delivered", "unexpected state: " + item["state"])
        delivery = Delivery(**item["delivery"])
        require((delivery.task, delivery.run, delivery.session, delivery.revision, delivery.source,
                 delivery.base) == (item["task"], item["run"], item["session"], item["revision"],
                                    config.digest, config.commit), "unexpected delivery")
        dest = output / ("revision-" + str(delivery.revision))
        dest.mkdir(mode=0o700)
        patch = dest / "delivery.patch"
        patch.write_bytes(base64.b64decode(item["patch"], validate=True))
        root = delivery.replay(config.repo, patch, dest / "replay")
        report = review(delivery, root, config.verifier, config.required, dest,
                        allow_rework=not prior and config.one_rework, expected=config.verifier_sha256,
                        guards=guards)
        print("decision", report["decision"], flush=True)
        if report["decision"] != "rework":
            return report["decision"]
        prior = dict(delivery=vars(delivery), command=rework_request(report, delivery))
        # Persist before transport. A lost acknowledgement cannot cause a second submission.
        with (output / ("rework-" + str(delivery.revision) + ".json")).open("x") as f:
            json.dump(prior, f, ensure_ascii=False)
            f.flush()
            os.fsync(f.fileno())
        directory = os.open(output, os.O_RDONLY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
        require(time.monotonic() < limit, "deadline reached before rework")
        result = exchange(prior)
        require(result.get("sent") is True and result.get("task") == delivery.task
                and result.get("run") == delivery.run, "rework acknowledgement missing")
    raise TimeoutError("bounded review elapsed")


def check_continuity(item, prior):
    source = prior["delivery"]
    expected = dict(source_worker_run_id=source["run"], artifact_id=source["artifact"],
                    artifact_sha256=source["digest"])
    require(item["task"] == source["task"] and item["session"] == source["session"]
            and item["revision"] > source["revision"] and item["run"] and item["run"] != source["run"]
            and item.get("rework_target") == expected,
            "rework not confirmed; reconcile before proceeding")


def main():
    parser = argparse.ArgumentParser()
    for name in ("output", "repo", "verifier", "transport"):
        parser.add_argument("--" + name, type=Path, required=True)
    for name in ("task", "commit", "digest"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--required", type=lambda s: set(s.split(",")), required=True)
    parser.add_argument("--deadline", type=int, default=4500)
    parser.add_argument("--max-checks", type=int, default=12)
    parser.add_argument("--one-rework", action="store_true")
    args = parser.parse_args()

    sys.exit(run(args))


def run(args):
    def exchange(payload):
        ret = subprocess.run([str(args.transport.resolve())], input=json.dumps(payload).encode(),
                             check=True, stdout=subprocess.PIPE, timeout=60)
        return json.loads(ret.stdout)
    return 0 if drive(exchange, args) == "ready_for_acceptance" else 1


if __name__ == "__main__":
    os.umask(0o077)
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as error:
        print("Review stopped:", error, file=sys.stderr)
        sys.exit(2)
