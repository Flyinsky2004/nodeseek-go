# 已修 bug 的属性回归测试映射

审计历史基线：`f1eaf04`（任务开始时的分支基线）。本任务后续产生的本地提交
（`ca57d48` 及收敛提交）不改变被审计的 11 个历史提交，本文档也不以 worktree
当前 HEAD 作为历史基线。

审计范围：基线可见的 11 个提交（`git log --oneline`）。所有行为结论均来自
`git show` 的 diff、README/CLAUDE.md 契约与仓库内数据，不凭提交标题推断。

新增测试：

- `historical_properties_test.go` —— 关键词匹配（6076927）、配置兼容
  （efd531a/524a00b）、Release 依赖门（5638b61）。
- `historical_smtp_test.go` —— 本地 SMTP fixture 捕获的启动测试邮件（c624cf7）
  与通知模板（cad876b），以及旧缓存 key 迁移/按源去重（524a00b）。

测试用标准库 `testing.Fuzz`（多种子）、确定性 `math/rand` 生成器和独立短
oracle；不使用 `t.Parallel`，改动的全局配置/缓存均恢复；SMTP/RSS 均使用
`127.0.0.1` 临时端口，不向真实服务发请求。为收敛范围，矩阵/资产名配对不再重复
（已有 `release_workflow_test.go`），邮件开关组合、更新器校验和/降级等已有测试
（`config_test.go`、`update_test.go`）也不重复。

## 1. 可见修复的分母清单

| # | commit | 提交标题 | 可证实的修复 / 当前契约 | 属性覆盖 |
|---|--------|----------|--------------------------|----------|
| 1 | `8c3cb24` | init: v.0.0.1 | 初始版本，无修复 | 不适用 |
| 2 | `cad876b` | fix: 邮件模板优化 | 通知邮件模板重写：`viewport`、`h1` 头部、分区标签；旧模板依赖 `%%` 转义 | `TestHistoricalNotificationEmailProperties` |
| 3 | `c624cf7` | fix: 启动测试邮件 | 启动时发送配置自检邮件（RSS 源/关键词/频率/收件人/时间） | `TestHistoricalStartupEmailProperties` |
| 4 | `494d10f` | feat: tg | 新增 Telegram；遍历前快照关键词（并发加固） | 部分：既有 `telegram_menu_test.go` 并发测试覆盖相邻路径；`checkRSS` 快照未新增运行时属性（§4） |
| 5 | `6076927` | fix: 匹配规则 | 大小写不敏感；空格分词需全部出现；token 可跨标题/描述 | `TestHistoricalKeywordMatcherCounterexamples`、`FuzzHistoricalKeywordMatcher` |
| 6 | `011a2f5` | feat: 邮件通知开关 | `email.disabled` 与 `emailEnabled()` 的 AND 门 | 既有 `TestEmailAndTelegramEnabled`（`config_test.go`）已覆盖，不重复 |
| 7 | `efd531a` | feat: linux.do | 多源；旧版单 `rss.url` 回退；string 关键词兼容；`dc:creator` 优先；旧缓存 key 迁移 | `TestHistoricalConfigCompatibility`、`TestHistoricalSentCacheCompatibilityProperties` |
| 8 | `3062498` | chore: Go 版本升级 | 无行为变化 | 不适用 |
| 9 | `524a00b` | feat: Telegram 菜单、二进制更新与 Release 自动构建 | 拆分文件并保留旧配置/缓存兼容契约；更新器要求 `checksums.txt` 且安装前复核 tag/asset/checksum | 兼容面由上两项属性覆盖；更新流程已有 `update_test.go`；发布端 checksums 门槛见 §4 |
| 10 | `5638b61` | fix: 提交依赖校验文件并修复 Release CI | 提交 `go.sum`、取消 ignore、两处依赖校验步骤位于 Test/Build 之前 | `TestHistoricalReleaseDependencyGates`、`TestHistoricalReleaseGateMutations` |
| 11 | `f1eaf04` | ci: 启用 -race 并锁定发布矩阵 | `go test -race`；matrix 与 `supportedPlatforms`/`assetNameFor` 一致 | 既有 `TestReleaseWorkflowMatchesUpdater`（`release_workflow_test.go`）已覆盖，不重复 |

分母结论：11 个提交中 4 个显式 fix（`6076927`、`c624cf7`、`cad876b`、`5638b61`）
全部转为属性；非 fix 提交中 `f1eaf04`、`524a00b`、`efd531a`、`011a2f5` 的可证实
契约已覆盖或由既有测试覆盖，`494d10f` 部分覆盖；`8c3cb24`、`3062498` 无 bug。

## 2. 属性 ↔ 历史证据映射

| 属性 | 绑定 commit | 历史反例 | 可变输入 | 期望 / oracle | 测试标识 |
|------|-------------|----------|----------|----------------|----------|
| 词组匹配 | `6076927` | 旧实现要求整条关键词、大小写敏感、单字段 `strings.Contains`；`Claude  Code`、`Code Claude`、分列两字段、带首尾空格的关键词均漏配 | 7 个历史反例 + 3 个边界种子 + 12 个确定性生成种子，均由同一个 Fuzz 消费 | 所有空格分词（`strings.Fields`）不区分大小写地出现在标题或描述中才匹配；oracle 使用与契约相同的 Unicode 小写规范化，再用独立的 rune 窗口比较（非 `strings.Contains`）；重复关键词保持 2 倍计数 | `TestHistoricalKeywordMatcherCounterexamples`（旧算法必须失败）、`FuzzHistoricalKeywordMatcher` |
| 旧关键词格式 | `efd531a`、`524a00b` | 旧 `config.json` 使用 `["关键词"]`，新代码改用 `{text,source}` 对象 | 手工字符串数组 | 字符串数组按序 1:1 解码为 `Keyword{Text}` 且 `Source==""` | `TestHistoricalConfigCompatibility` |
| 旧 RSS 源回退 | `efd531a`、`524a00b` | 旧配置只有 `rss.url`；多源代码不能丢掉它 | 显式 feeds + legacy URL、仅 legacy URL | `rss.feeds` 优先；仅 URL 时合成 `{ID:"ns",Name:"NodeSeek"}` | 同左 |
| 作者兼容 | `efd531a`、`524a00b` | Linux.DO 用 `dc:creator`，NodeSeek 用 `creator` | 仅 creator、仅 dc、两者都有、都空 | `dc:creator` 优先，否则 `creator`，都空返回空串 | 同左 |
| 调度描述 | `c624cf7` | 启动邮件必须展示实际调度方式 | cron、均未配置 | `Cron: <expr>` / `未配置`（interval 分支由启动邮件正文覆盖） | 同左 |
| 启动测试邮件 | `c624cf7` | 修复前无启动测试邮件，SMTP 配错要到首次命中才暴露 | 双源、双收件人、带/不带 source 的关键词、interval=60 | 恰好 1 封 `text/html; charset=UTF-8`；SMTP 信封与配置一致；正文含真实 feed、关键词 `[source] text`、调度描述、收件人、可解析的启动时间与 cad876b 的 viewport 标记 | `TestHistoricalStartupEmailProperties` |
| 通知邮件模板 | `cad876b` | 旧模板为彩色渐变、`h2` 头、无 viewport、CSS 含 `%%` 转义 | 标题/描述/分类/作者/链接/时间、`dc:creator` 优先、双收件人、`{title}`+`{source}` 模板 | 主题完全替换且无花括号残留；正文含真实字段值、关键词 chip、`<h1>标题</h1>`、viewport、分区标签与链接；无 `%%`/`%!` 等渲染残留 | `TestHistoricalNotificationEmailProperties` |
| 缓存迁移 + 按源去重 | `524a00b`（源起 `efd531a`） | 旧版本以裸 GUID 存缓存；多源改造后若直接改用 `feedID:guid` 会重发旧帖，若仍用裸 GUID 会压制第二个源 | 两个源共享同一 GUID；裸 key `guid-1` 已存在 | 第一个源迁移为 `ns:guid-1` 且时间戳保留、不重发；第二个源独立发送 1 封 `Linux.DO` 通知并写入 `ld:guid-1`；裸 key 删除 | `TestHistoricalSentCacheCompatibilityProperties` |
| 依赖门位置 | `5638b61` | 修复前 CI 未提交 `go.sum`、未在 Test/Build 前校验依赖 | 真实 workflow 文本 + 4 个定向变体 | test/build 各含一个依赖门（`go mod download`、`go mod verify`、`git diff --exit-code -- go.mod go.sum`）且位于 Test/Build 之前；`go.sum` 已提交且未被 `.gitignore` 忽略 | `TestHistoricalReleaseDependencyGates` |
| 依赖门承重 | `5638b61` | 同上 | 删除 test/build 门、把门移到 Test 之后、把 `go mod verify` 换成 `true` | 每个变体都必须被同一小范围解析器检出 | `TestHistoricalReleaseGateMutations` |

## 3. Release 属性的收敛范围

按 `5638b61` 所需的 jobs/steps/命令窗口做小范围提取：用正则定位 `  test:` /
`  build:` job 块和缩进为 6 的 `- ` 步骤，解析名字与 `run:` 块；没有通用 YAML
解析器，也不把注释当步骤。矩阵/资产名配对已由 `release_workflow_test.go`
（`f1eaf04`）验证，本任务不再重复；本任务只补原测试未覆盖的依赖门及其变体。
变体从真实 workflow 文本删除/移动/弱化对应步骤后重新提取，证明检查承重。
不启动 GitHub Actions，不下载依赖。

## 4. 未覆盖项与具体原因

1. **启动邮件“失败不阻断主流程”与“仅在 emailEnabled 时发送”**：位于 `main()`，
   会读取可执行目录配置并进入调度循环，没有可注入 seam；生产源码只读，未重构。
   本任务只对 `sendTestEmail` 的协议/正文属性做自动化，启动门控以 diff 静态举证。
2. **`cad876b` 的纯视觉 CSS（颜色、圆角、过渡、阴影删除）**：不做整模板快照，
   只断言 diff 中可解释的结构与语义字段。
3. **`494d10f` 的关键词快照并发加固**：真实数据竞争需要运行（尤其 `-race`）；
   本次 YOLO 验收只编译。既有 `telegram_menu_test.go` 覆盖相邻并发路径，
   `checkRSS` 快照未新增运行时属性。
4. **发布端 checksums 门槛**：属于 `524a00b`，更新器侧（缺 checksums、校验和
   变化、下载失败、降级拒绝）已由 `update_test.go` 覆盖；workflow 侧的
   `sha256sum`/数量门按收敛要求未重复自动化。
5. **缓存 30 天过期**：README 契约，非上述四个显式 fix；为收敛范围未新增属性。
6. **启动邮件的 cron/未配置调度变体**：仅 `getScheduleDesc` 的 cron/未配置分支
   在配置兼容测试中检查；启动邮件正文只覆盖 interval 分支。
7. **`8c3cb24`、`3062498`**：初始提交与 Go 版本升级，无 bug，不构造属性。
8. **README 陈旧描述**：`README.md` 第 7 条“关键词匹配：大小写敏感”与
   `6076927` 之后的代码/diff 矛盾；README 属于只读范围，未修改，记录为文档缺口。
9. 所有新增测试按 YOLO 只编译、未运行，因此不声称任何红绿结果。

## 5. 规模与验收

两个测试文件合计 743 行（properties 360 + smtp 383），略高于 500–650 行的目标：
其中本地 SMTP 协议/MIME fixture 约 180 行是捕获真实邮件协议与正文的最小设施，
其余为四个显式 fix 的历史反例、生成器和变体证据；已从初版 1,971 行收敛至此，
去掉了通用 YAML 解析器、矩阵重复验证与较弱兼容变体，未再牺牲证据做进一步压缩。

实际执行的命令与结果记录在任务 `result.txt`。结论是“构建级通过，测试未跑”：
`go build -o /dev/null ./...`、`go test -run '^$' ./...`（仅编译测试）、
`go vet ./...`、`gofmt`（仅两个新增 Go 文件）与 `git diff --check` 均无错误。
未执行常规测试、fuzz 或其他测试套件。
