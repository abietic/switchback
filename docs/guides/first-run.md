# 离线核对仓库快照和补丁

准备 Git、Python 3.10+ 和一个有提交的 Switchback checkout。以下例子在仓库根目录运行，只读取本地 Git 对象，用临时目录演示一份补丁对原提交的影响。未提交的改动不会进入快照。无需服务或账号。

## 导出、重放，再故意给错摘要

示例取当前 `HEAD`，在导出的副本里添加 `delivery-example.txt`。第二次重放只改补丁摘要。临时目录退出时自动回收。

```sh
python3 -B - <<'PY'
import hashlib, json, pathlib, subprocess, sys, tempfile

base = subprocess.check_output(["git", "rev-parse", "HEAD^{commit}"], text=True).strip()
def workspace(action, out, *args):
    return subprocess.run([sys.executable, "scripts/repository_workspace.py", action,
                           "--repo", ".", "--commit", base, "--output", out, *args],
                          text=True, capture_output=True)

with tempfile.TemporaryDirectory() as tmp:
    root = pathlib.Path(tmp)
    result = workspace("prepare", root / "base")
    if result.returncode:
        sys.exit(result.stderr)
    manifest = json.loads((root / "base/manifest.json").read_text())
    print("commit", manifest["commit"], "source_sha256", manifest["source_sha256"])
    patch = root / "example.patch"
    patch.write_bytes(b"--- /dev/null\n+++ b/delivery-example.txt\n@@ -0,0 +1 @@\n+verified\n")
    digest = hashlib.sha256(patch.read_bytes()).hexdigest()
    args = ["--expect-source-sha256", manifest["source_sha256"], "--patch", patch, "--sha256"]
    ok = workspace("replay", root / "ok", *args, "sha256:" + digest)
    if ok.returncode:
        sys.exit(ok.stderr)
    if (root / "base/source/delivery-example.txt").exists():
        sys.exit("unexpected file in baseline")
    if (root / "ok/source/delivery-example.txt").read_text() != "verified\n":
        sys.exit("replay content differs")
    bad = workspace("replay", root / "bad", *args, "sha256:" + "0" * 64)
    if not bad.returncode or "Artifact SHA-256 mismatch" not in bad.stderr or (root / "bad").exists():
        sys.exit("expected digest rejection and no output directory")
    print("replay OK, wrong digest rejected")
PY
```

第一行给出完整提交和源码树摘要。看到 `replay OK, wrong digest rejected` 时，正确补丁已在独立副本中应用，错误补丁没有留下输出目录。真实验收时用服务端回执中的预期摘要，本例自行计算摘要只用于演示。

## 三种值分别从哪里来

| 值 | 来源与格式 | 用途 |
| --- | --- | --- |
| `--commit` | `git rev-parse` 返回的完整小写提交 ID | 确定导出哪些 Git 对象。分支名和短 SHA 不可用 |
| `--expect-source-sha256` | 可信快照清单的 `source_sha256`，64 位小写十六进制，不加前缀 | 可选，在应用补丁前检查干净文件树，包含路径、权限和内容 |
| `--sha256` | 冻结 patch 的 Artifact 摘要，支持 `sha256:` 前缀或裸小写摘要 | `replay` 必填，验证补丁字节。`prepare` 不接收补丁参数 |

`replay` 的 `source_sha256` 仍指干净基线。源仓库包含符号链接或子模块时，导出会拒绝该条目。详情见[导出脚本](../../scripts/repository_workspace.py)及[回归测试](../../test/acceptance/repositorycoding/test_repository_workspace.py)。

准备交付时按[仓库编码手册](../runbooks/repository-coding.md)保留正式快照并独立复测。仅导出成功还没有创建 Task。
