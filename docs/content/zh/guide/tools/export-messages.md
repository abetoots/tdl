---
title: "导出消息"
weight: 30
---

# 导出消息

以 JSON 格式导出聊天、频道、群组等中的媒体消息。

{{< include "snippets/chat.md" >}}

{{< hint info >}}
空的 CHAT 表示“收藏夹”
{{< /hint >}}

## 所有消息

将包含媒体的所有消息导出到 `tdl-export.json`

{{< command >}}
tdl chat export -c CHAT
{{< /command >}}

## 从主题/回复中导出

从特定主题导出媒体消息：
{{< hint info >}}
获取主题 ID 的方式：

1. 消息链接：`https://t.me/c/1492447836/251011/269724`（`251011` 是主题 ID）
2. `tdl chat ls` 命令
   {{< /hint >}}

{{< command >}}
tdl chat export -c CHAT --topic TOPIC_ID
{{< /command >}}

从特定频道帖子的回复中导出媒体消息：

{{< command >}}
tdl chat export -c CHAT --reply POST_ID
{{< /command >}}

## 自定义路径

指定输出文件路径进行导出。默认：`tdl-export.json`。

{{< command >}}
tdl chat export -c CHAT -o /path/to/output.json
{{< /command >}}

## 从现有列表之后导出

使用 tdl 或 Telegram Desktop 已导出的 JSON 列表，仅下载同一聊天中的较新消息。
在 Telegram Desktop 中，打开该聊天，选择**导出聊天记录**（Export chat history），并选用 JSON 格式。
私聊和普通群组的消息 ID 按账号分配，因此请使用同一账号导出的列表。频道和超级群组的消息 ID 在各账号之间一致。

{{< command >}}
tdl chat export -c CHAT --after old.json -o new.json
tdl dl -f new.json
{{< /command >}}

`--after` 只读取列表，不检查已下载的文件：无论 `tdl dl -f old.json` 是否已完成都可以使用，移动或删除过的文件也没有影响。`old.json` 中未下载完的文件不会出现在 `new.json` 中，请继续通过 `old.json` 下载。请保留列表文件本身，下一轮导出需要用到它。

后续导出时，可以为每份列表重复指定 `--after`，例如 `--after old.json --after new.json`，并选择新的输出路径。导出只包含消息 ID 大于这些列表中最大消息 ID 的消息。两轮之间更改 `--topic`、`--reply`、`-f`、`--all` 或导出范围，可能导致低于下一轮截止 ID 的部分消息未收录在任何列表中。

旧版 tdl 在导出中断后可能留下格式有效但缺少消息的 JSON 列表。tdl 无法识别这类列表。使用 `--after` 读取这类列表时，列表遗漏的较早消息会被跳过。

## 自定义类型

### 时间范围

根据特定的时间戳范围进行导出。默认：`1970-01-01` - `当前`

{{< command >}}
tdl chat export -c CHAT -T time -i 1665700000,1665761624
{{< /command >}}

`time` 也是 `-T` 选项的默认值，因此您可以省略它

{{< command >}}
tdl chat export -c CHAT -i 1665700000,1665761624
{{< /command >}}

### ID 范围

根据特定的消息 ID 范围进行导出。默认：`0` - `最新`

{{< command >}}
tdl chat export -c CHAT -T id -i 100,500
{{< /command >}}

### 最新

导出最后 100 条媒体文件：

{{< command >}}
tdl chat export -c CHAT -T last -i 100
{{< /command >}}

## 过滤

请参考[过滤器指南](/zh/reference/expr)以获取有关过滤器的基本知识。

列出所有可用的过滤字段：

{{< command >}}
tdl chat export -c CHAT -f -
{{< /command >}}

导出最后的 10 个媒体文件，其中 `大小 > 5MiB` 且 `查看次数 > 200`：

{{< command >}}
tdl chat export -c CHAT -T last -i 10 -f "Views>200 && Media.Name endsWith '.zip' && Media.Size > 5*1024*1024"
{{< /command >}}

## 包含内容

附带消息内容：

{{< command >}}
tdl chat export -c CHAT --with-content
{{< /command >}}

## 原始数据

导出 Telegram MTProto 原始消息结构，用于调试。

{{< command >}}
tdl chat export -c CHAT --raw
{{< /command >}}

## 非媒体消息

导出包括非媒体消息的所有消息，用于调试/备份。

{{< command >}}
tdl chat export -c CHAT --all
{{< /command >}}
