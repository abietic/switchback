# 在本地重放一份补丁

你会得到两份同一提交的副本。重放后，只有第二份多出 `delivery-example.txt`。这个例子不创建 Task，不需要 Docker 或模型，退出时清理临时目录。

在有提交的 Switchback 仓库根目录执行。需要 Git、Python 3.10+ 和 POSIX shell。未提交的改动不会进入快照。

```sh
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  base=$(git rev-parse 'HEAD^{commit}')
  python3 -B scripts/repository_workspace.py prepare \
    --repo . --commit "$base" --output "$work/base"

  printf '%s\n' '--- /dev/null' '+++ b/delivery-example.txt' '@@ -0,0 +1 @@' '+verified' > "$work/add.patch"
  digest=$(python3 -c 'import hashlib, sys; print(hashlib.sha256(sys.stdin.buffer.read()).hexdigest())' < "$work/add.patch")
  python3 -B scripts/repository_workspace.py replay \
    --repo . --commit "$base" --output "$work/replay" \
    --patch "$work/add.patch" --sha256 "sha256:$digest"

  test ! -e "$work/base/source/delivery-example.txt"
  cat "$work/replay/source/delivery-example.txt"
)
```

两行 JSON 应显示相同的 `commit` 和 `source_sha256`。第二行多出 `patch_sha256`。最后一行是 `verified`。这说明补丁能应用，尚未证明改动符合需求。

**试一次失败。** 把 `"sha256:$digest"` 换成 `"sha256:$(printf '%064d' 0)"`，其他内容不变。重放应报 `Artifact SHA-256 mismatch`，不会执行最后的 `cat`。脚本会移除这次失败的输出目录，原目录已存在时则直接拒绝创建。

## 三种值分别从哪里来

| 参数 | 正式交付时的来源 | 接受的格式 |
| --- | --- | --- |
| `--commit` | 交付绑定的 Git 提交 | 完整小写 ID，不能用分支名或短 SHA |
| `--expect-source-sha256` | 可信快照清单里的 `source_sha256` | 可选，64 位小写十六进制，不加前缀。校验路径、权限和文件内容 |
| `--sha256` | 同一版补丁 Artifact 的服务端摘要 | `replay` 必填，64 位小写十六进制，可带 `sha256:` 前缀 |

示例自己算摘要只是为了演示。已下载正式补丁时，请用[交付回执和原快照独立复测](../runbooks/repository-coding.md#重放交付的补丁)。将下载文件自算的摘要当预期值，无法发现下载前后的内容差异。

[命令实现](../../scripts/repository_workspace.py) · [成功与拒绝测试](../../test/acceptance/repositorycoding/test_repository_workspace.py) · [排查导出失败](troubleshooting.md)
