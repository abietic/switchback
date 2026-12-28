"""Small, stable operator errors. Never forward raw probe output to a Worker."""
import hashlib
import json
import re


class Blocked(ValueError):
    pass


def require(condition, reason):
    if not condition:
        raise Blocked(reason)


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, allow_nan=False).encode()).hexdigest()


def full_id(value):
    return isinstance(value, str) and re.fullmatch("[a-f0-9]{64}", value) is not None


def image_id(value):
    return isinstance(value, str) and value.startswith("sha256:") and full_id(value[7:])


def count(value):
    return type(value) is int and value >= 0
