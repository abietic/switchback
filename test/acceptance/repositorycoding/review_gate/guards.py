"""Opt-in project rules. The only messages sent to Workers come from trusted declarations."""
from dataclasses import dataclass
from fnmatch import fnmatchcase
import json
from pathlib import Path
import re

from .policy import invoke, require, sha, tree, unique_keys


KEY = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,63}")
PHASES = {"healthy", "injected", "during", "restored", "recovered"}
SCOPE = "file_scope"


def fingerprint(value):
    return sha(json.dumps(value, sort_keys=True, separators=(",", ":")).encode())


def patterns(items):
    return (isinstance(items, list) and len(items) <= 128 and
            all(isinstance(x, str) and 0 < len(x) <= 240 and
                all(re.fullmatch(r"[-A-Za-z0-9_.*]+", part) and part not in (".", "..", ".git")
                    and "**" not in part for part in x.split("/")) for x in items))


def matches(name, globs):
    parts = name.split("/")
    for glob in globs:
        rule = glob.split("/")
        if len(parts) == len(rule) and all(fnmatchcase(a, b) for a, b in zip(parts, rule)):
            return True
    return False


def validate_rules(rules, required):
    require(isinstance(rules, dict) and set(rules) - {"require_new"} ==
            {"schema", "editable", "protected", "diagnostics", "faults"} and
            rules["schema"] == "switchback.review-rules.v1", "invalid rules")
    require(patterns(rules["editable"]) and rules["editable"] and
            patterns(rules["protected"]) and patterns(rules.get("require_new", [])), "invalid file rules")
    faults = rules["faults"]
    require(isinstance(faults, list) and 0 < len(faults) <= 32 and
            all(isinstance(k, str) and KEY.fullmatch(k) for k in faults) and
            len(faults) == len(set(faults)) and not set(faults).intersection(required),
            "invalid fault list")
    checks = set(required) | set(faults)
    require(SCOPE not in checks and len(checks) <= 100 and all(KEY.fullmatch(k) for k in checks),
            "invalid guarded checks")
    messages = rules["diagnostics"]
    require(isinstance(messages, dict) and messages.keys() <= checks,
            "unregistered diagnostic check")
    for options in messages.values():
        require(isinstance(options, dict) and 0 < len(options) <= 64, "invalid diagnostic codes")
        for code, message in options.items():
            require(KEY.fullmatch(code) and isinstance(message, str) and message.isprintable()
                    and 0 < len(message.strip()) <= len(message) <= 240
                    and not re.search(r"[/\\]|(?i:bearer\s|private key|password\s*=)", message),
                    "unsafe diagnostic template")


def read_input(path, label):
    try:
        return path.read_bytes()
    except OSError:
        raise ValueError(f"{label} is unreadable") from None


def register_rules(path, fault_verifier, repo, directory, required):
    if path is None and fault_verifier is None:
        return None
    require(path is not None and fault_verifier is not None, "rules and fault verifier required")
    for p in (path, fault_verifier):
        require(not p.is_symlink() and p.is_file() and not p.resolve().is_relative_to(repo)
                and not p.resolve().is_relative_to(directory), "unsafe operator input")
    require(path.stat().st_size <= 65536, "rules too large")
    rules = json.loads(read_input(path, "review rules"), object_pairs_hook=unique_keys)
    validate_rules(rules, required)
    return dict(rules=rules, rules_sha256=fingerprint(rules),
                fault_verifier=str(fault_verifier.resolve()),
                fault_sha256=sha(read_input(fault_verifier, "fault verifier")))


def inventory(folder):
    return {p.relative_to(folder).as_posix(): (sha(p.read_bytes()), bool(p.stat().st_mode & 0o111))
            for p in folder.rglob("*") if p.is_file()}


def violations(base, candidate, rules, mode):
    """Both inputs pass tree() first. New tests may be added without weakening existing ones."""
    changes = []
    for name in sorted(base.keys() | candidate.keys()):
        if base.get(name) == candidate.get(name):
            continue
        if name in base and matches(name, rules["protected"]):
            reason = "protected"
        elif not matches(name, rules["editable"]):
            reason = "outside editable paths"
        elif name in candidate and candidate[name][1] != base.get(name, (None, False))[1]:
            reason = "executable bit"
        else:
            continue
        # A new filename can contain arbitrary text. Only echo known, simple baseline paths.
        if name in base and re.fullmatch(r"[-A-Za-z0-9_./]{1,160}", name):
            reason += " " + name
        changes.append(reason)
    additions = rules.get("require_new")
    if (additions and not changes and (mode == "accept" or mode == "test" and base != candidate)
            and not any(matches(k, additions) for k in candidate.keys() - base.keys())):
        changes.append("add a new file matching one of " + ", ".join(additions)[:320])
    return changes


def safe_locations(raw, names, base, candidate):
    """Never repeat a candidate-supplied file name, absolute path or line of code."""
    locations = raw.get("locations", {})
    require(isinstance(locations, dict) and locations.keys() <= names, "unexpected location")
    result = {}
    for check, loc in locations.items():
        require(isinstance(loc, dict) and loc.keys() == {"path", "line"} and
                isinstance(loc["path"], str) and loc["path"] in candidate and
                type(loc["line"]) is int and 0 < loc["line"] <= 1000000, "invalid location")
        path = loc["path"]
        if path not in base or not re.fullmatch(r"[-A-Za-z0-9_./]{1,160}", path):
            path = "candidate file"
        result[check] = f"{path}:{loc['line']}"
    return result


def safe_result(raw, rules, names, *, probe=False):
    checks = raw["checks"]
    require(checks.keys() <= names, "unexpected check")
    codes = raw.get("diagnostics", {})
    failed = {k for k, passed in checks.items() if not passed}
    approved = rules["diagnostics"]
    require(isinstance(codes, dict) and codes.keys() <= failed and
            (failed & approved.keys()) <= codes.keys() and
            all(isinstance(v, str) and v in approved.get(k, {}) for k, v in codes.items()),
            "unexpected or missing diagnostic")
    facts = {}
    if probe:
        facts = raw.get("faults")
        require(checks.keys() == names and isinstance(facts, dict) and facts.keys() == names,
                "missing fault evidence")
        for k, phases in facts.items():
            require(isinstance(phases, dict) and phases.keys() == PHASES and
                    all(type(x) is bool for x in phases.values()), "invalid fault evidence")
            require(phases["injected"] and phases["restored"], "unconfirmed injection or cleanup")
            require(checks[k] == all(phases.values()), "inconsistent fault result")
    return checks, codes, facts


@dataclass(frozen=True)
class Guards:
    base: Path
    digest: str
    spec: dict

    def validate(self, required, repo, directory):
        require(isinstance(self.spec, dict) and set(self.spec) ==
                {"rules", "rules_sha256", "fault_verifier", "fault_sha256"}, "invalid guards")
        validate_rules(self.spec["rules"], required)
        entry = Path(self.spec["fault_verifier"])
        require(not entry.is_relative_to(repo) and not entry.is_relative_to(directory),
                "unsafe fault verifier")
        # Profile.validate checks the source tree during registration and load.
        self.check_program()

    def check_pins(self):
        self.check_program()
        require(self.base.resolve() == self.base and self.base.is_dir() and tree(self.base) == self.digest,
                "guarded baseline changed")

    def check_program(self):
        entry = Path(self.spec["fault_verifier"])
        require(fingerprint(self.spec["rules"]) == self.spec["rules_sha256"] and
                entry.resolve() == entry and entry.is_file() and
                sha(read_input(entry, "fault verifier")) == self.spec["fault_sha256"],
                "guarded inputs changed")

    def binding(self):
        return {k: self.spec[k] for k in ("rules_sha256", "fault_sha256")}

    def verify(self, root, verifier, mode, required, expected):
        self.check_pins()
        rules = self.spec["rules"]
        digest = tree(root)
        base, candidate = inventory(self.base), inventory(root)
        blocked = violations(base, candidate, rules, mode)
        result = dict(source=digest, mode=mode, checks={SCOPE: not blocked}, diagnostics={},
                      faults={}, locations={}, guards=self.binding())
        if blocked:
            result.update(status="fail", feedback="File boundary violation: " +
                          ", ".join(blocked[:5]), violation_count=len(blocked))
        else:
            names = set(required)
            raw = invoke(root, verifier, mode, names, expected, digest)
            checks, codes, _ = safe_result(raw, rules, names)
            result["locations"] = safe_locations(raw, codes.keys(), base, candidate)
            result["checks"].update(checks)
            result["diagnostics"].update(codes)
            if mode != "build" and raw["status"] == "pass":
                self.check_pins()
                faults = set(rules["faults"])
                raw = invoke(root, Path(self.spec["fault_verifier"]), mode, faults,
                             self.spec["fault_sha256"], digest)
                checks, codes, phases = safe_result(raw, rules, faults, probe=True)
                result["checks"].update(checks)
                result["diagnostics"].update(codes)
                result["locations"].update(safe_locations(raw, codes.keys(), base, candidate))
                result["faults"] = phases
            messages = []
            for key, passed in result["checks"].items():
                if not passed:
                    code = result["diagnostics"].get(key)
                    text = rules["diagnostics"][key][code] if code else "check failed"
                    stages = [k for k, ok in result["faults"].get(key, {}).items() if not ok]
                    phase = " (" + ", ".join(sorted(stages)) + ")" if stages else ""
                    location = result["locations"].get(key)
                    where = " at " + location if location else ""
                    messages.append(key + phase + where + ": " + text)
            result.update(status="fail" if messages else "pass",
                          feedback=" | ".join(messages)[:1600] or "OK")
        self.check_pins()
        require(tree(root) == digest and verifier.resolve() == verifier and
                sha(verifier.read_bytes()) == expected, "review inputs changed")
        return result
