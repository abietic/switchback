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

## 怎样判断结果

在仓库根目录运行[完整示例](#在本地重放一份补丁)，保留两端的圆括号。先按原样运行，再只把 `"sha256:$digest"` 换成 `"sha256:$(printf '%064d' 0)"` 重跑。每次执行后立即在同一终端用 `echo "$?"` 读退出码。

| 输入 | 这段命令的退出码 | 标准输出 | 标准错误 |
| --- | --- | --- | --- |
| 示例补丁与原摘要 | `0` | 两行 JSON，依次是快照和重放回执，最后一行 `verified` | 无摘要错误 |
| 同一补丁与全零摘要 | `1` | **仍有第一行快照**，没有重放回执或 `verified` | `empty patch or Artifact SHA-256 mismatch` |

**不要把整段直接管给 JSON 解析器。** 成功时有两条记录和一行纯文本，失败时反而可能只剩一条合法 JSON。默认 `sh` 管道的 `$?` 取最后一条命令的退出码，解析成功会掩盖重放失败。

脚本应分别捕获 `prepare` 和 `replay` 的标准输出，先查各自退出码，再解析单条 JSON。前者的 `schema` 是 `switchback.repository-snapshot.v1`，后者是 `switchback.repository-replay.v1`。核对两份回执的 `commit` 和 `source_sha256` 相同，第二份的 `patch_sha256` 对应预期补丁。应用后还要跑项目测试。

示例退出时会清理临时目录，改回正确摘要即可从头重跑。单独执行 `replay` 遇到上述摘要错误会清理本次新建的输出目录。看到 `File exists` 则保留原目录，另选新路径。

## 三种值分别从哪里来

| 参数 | 正式交付时的来源 | 接受的格式 |
| --- | --- | --- |
| `--commit` | 交付绑定的 Git 提交 | 完整小写 ID，不能用分支名或短 SHA |
| `--expect-source-sha256` | 可信快照清单里的 `source_sha256` | 可选，64 位小写十六进制，不加前缀。校验路径、权限和文件内容 |
| `--sha256` | 同一版补丁 Artifact 的服务端摘要 | `replay` 必填，64 位小写十六进制，可带 `sha256:` 前缀 |

示例自己算摘要只是为了演示。已下载正式补丁时，请用[交付回执和原快照独立复测](../runbooks/repository-coding.md#重放交付的补丁)。将下载文件自算的摘要当预期值，无法发现下载前后的内容差异。

[命令实现](../../scripts/repository_workspace.py) · [成功与拒绝测试](../../test/acceptance/repositorycoding/test_repository_workspace.py) · [排查导出失败](troubleshooting.md)
