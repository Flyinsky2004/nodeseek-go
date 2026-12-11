# 已修 bug 的属性回归测试映射

审计基线：`f1eaf04`（本 worktree 当前 HEAD，`claude/ns-bug-properties`）。
审计范围：基线可见的 11 个提交（`git log --oneline`）。所有行为结论均来自
`git show` 的 diff、README/CLAUDE.md 契约与仓库内数据，不凭提交标题推断。

本次新增的测试位于：

- `historical_properties_test.go` —— 关键词匹配、配置/缓存兼容、Release workflow 结构属性。
- `historical_smtp_test.go` —— 本地 SMTP fixture 捕获的启动/通知邮件属性，以及旧缓存 key 迁移与按源去重的端到端属性。

测试使用标准库 `testing.Fuzz`（含多组种子）、确定性 `math/rand` 生成器和独立
oracle；不使用 `t.Parallel`，测试内改动的全局配置/缓存均恢复；SMTP/RSS 均使用
`127.0.0.1` 临时端口，不向真实服务发请求。按 YOLO 构建级验收，测试只编译未运行。

## 1. 可见修复的分母清单

| # | commit | 提交标题 | 可证实的修复 / 当前契约 | 属性覆盖 |
|---|--------|----------|--------------------------|----------|
| 1 | `8c3cb24` | init: v.0.0.1 | 初始版本，无修复 | 不适用 |
| 2 | `cad876b` | fix: 邮件模板优化 | 通知邮件模板重写：`viewport`、`h1` 头部、分区标签、黑白样式；旧模板依赖 `%%` 转义 | `TestHistoricalNotificationEmailProperties` |
| 3 | `c624cf7` | fix: 启动测试邮件 | 启动时发送配置自检邮件（RSS 源/关键词/频率/收件人/时间） | `TestHistoricalStartupTestEmailProperties` |
| 4 | `494d10f` | feat: tg | 新增 Telegram；遍历前快照关键词（并发加固） | 部分：既有 `telegram_menu_test.go` 并发测试覆盖相邻路径；`checkRSS` 快照未新增属性（缺口见 §4） |
| 5 | `6076927` | fix: 匹配规则 | 大小写不敏感；空格分词需全部出现；token 可跨标题/描述 | `TestHistoricalKeywordMatcherOldCounterexamples`、`TestHistoricalKeywordMatcherBoundaries`、`TestHistoricalKeywordMatcherGenerated`、`FuzzHistoricalKeywordMatcher` |
| 6 | `011a2f5` | feat: 邮件通知开关 | `email.disabled` 与 `emailEnabled()` 的 AND 门 | `TestHistoricalEmailEnabledGateProperties` |
| 7 | `efd531a` | feat: linux.do | 多源；旧版单 `rss.url` 回退；string 关键词兼容；`dc:creator` 优先；旧缓存 key 迁移 | `TestHistoricalKeywordListCompatibility`、`TestHistoricalFeedFallbackProperties`、`TestHistoricalCreatorCompatibility`、`TestHistoricalSentCacheCompatibilityProperties` |
| 8 | `3062498` | chore: Go 版本升级到 1.27.3 | 无行为变化 | 不适用 |
| 9 | `524a00b` | feat: Telegram 菜单、二进制更新与 Release 自动构建 | 拆分文件并保留旧配置/缓存兼容契约；更新器要求 `checksums.txt` 且安装前复核 tag/asset/checksum | 兼容面由第 7 项属性覆盖；发布端 checksums/资源名属性见 §3；更新流程细节已有 `update_test.go` |
| 10 | `5638b61` | fix: 提交依赖校验文件并修复 Release CI | 提交 `go.sum`、取消 ignore、两处 `go mod verify` 门位于 Test/Build 之前、`cache-dependency-path: go.sum`、`GOFLAGS=-mod=readonly` | `TestHistoricalReleaseWorkflowContract`、`TestHistoricalReleaseDependencyFiles`、`TestHistoricalReleaseWorkflowMutations` |
| 11 | `f1eaf04` | ci: 启用 -race 测试并用测试锁定发布矩阵与更新器一致 | `go test -race`；matrix 与 `supportedPlatforms`/`assetNameFor` 完全一致；资产命名与更新器一致 | 同 §3 workflow 属性（与既有 `release_workflow_test.go` 互补） |

分母结论：11 个提交中 4 个显式 fix（`6076927`、`c624cf7`、`cad876b`、`5638b61`）全部转为属性；
非 fix 提交中 5 个含可证实的修复或兼容契约（`f1eaf04`、`524a00b`、`efd531a`、`011a2f5`、`494d10f`，最后一项部分覆盖）；
`8c3cb24`、`3062498` 无行为修复。

## 2. 属性 ↔ 历史证据映射

| 属性 | 绑定 commit | 历史反例（静态核对自 diff） | 可变输入 | 期望 / oracle | 测试标识 |
|------|-------------|------------------------------|----------|----------------|----------|
| 词组匹配 | `6076927` | 旧实现要求整条关键词、大小写敏感、单字段 `strings.Contains`：`Claude  Code`、`Code Claude`、`Claude`+`Code` 分列两字段、带首尾空格的关键词均漏配 | 7 组手工反例 + 60 组确定性生成（大小写/多空格/Tab/词序/字段拆分/不可能出现的 token） | 所有空格分词（`strings.Fields`）均不区分大小写地出现在标题或描述中才匹配；oracle 用 `(?i)` 正则独立实现；测试内保留旧算法 `oldMatcherMatch` 并断言反例仍失败 | `TestHistoricalKeywordMatcherOldCounterexamples`、`TestHistoricalKeywordMatcherGenerated` |
| 匹配边界 | `6076927` | 旧实现没有词组语义，边界/词中子串行为无固定契约 | 标题开头/结尾、中文括号相邻、`codex` 中的 `code`、仅描述命中、缺 token | 子串语义（非词边界）；缺失任一 token 不匹配 | `TestHistoricalKeywordMatcherBoundaries` |
| 匹配 fuzz | `6076927` | 种子即上述历史反例 | 任意 UTF-8（长度 ≤512，非法 UTF-8 跳过） | 语义 oracle + 大小写/空白/词序/重复关键词的变形不变式 | `FuzzHistoricalKeywordMatcher` |
| 启动测试邮件 | `c624cf7` | 修复前无启动测试邮件，SMTP 配错要到首次命中才暴露 | interval/cron/未配置三种调度；单源/多源/旧单 URL；1–2 个收件人；带/不带 source 的关键词 | 恰好 1 封 `text/html; charset=UTF-8`；MIME 头与 SMTP 信封收件人一致；正文含真实 feed、关键词 `[source] text`、调度描述、收件人、可解析的启动时间；含 cad876b 的 viewport 标记 | `TestHistoricalStartupTestEmailProperties` |
| 通知邮件模板 | `cad876b` | 旧模板为彩色渐变、`h2` 头、无 viewport、CSS 含 `%%` 转义 | 6 组生成/手工输入（标题、描述、分类、作者、链接、纯 `creator` 与 `dc:creator` 优先、多收件人） | `{title}`/`{source}` 完全替换且无花括号残留；正文含真实字段值、关键词 chip、`<h1>标题</h1>`、viewport、分区标签与链接；无 `%%`/`%!` 等渲染残留 | `TestHistoricalNotificationEmailProperties` |
| 旧缓存 key 迁移 | `524a00b`（源起 `efd531a`） | 旧版本以裸 GUID 存缓存；多源改造后若直接改用 `feedID:guid` 会重发旧帖 | 裸 key / 已带前缀 key / 全新条目 | 裸 key 迁移为 `ns:guid` 且时间戳保留、不重发、裸 key 删除；已带前缀 key 原样保留且不重发；新条目恰好发送 1 封并写入新 key | `TestHistoricalSentCacheCompatibilityProperties` |
| 按源去重 | `524a00b` | 裸 GUID 去重会让两个源中 GUID 相同的不同帖子互相压制 | 两个源共享同一 GUID，仅 `ns:guid` 已缓存 | `ns` 被抑制，`ld` 独立发送并写入 `ld:guid` | `TestHistoricalSentCacheCompatibilityProperties` |
| 缓存 30 天保留 | `524a00b`/README | 缓存过期规则只写在 README，旧实现无测试 | 31/90 天前与 1 小时/29 天前的条目 | 严格超过 30 天的条目加载时删除，较新的保留 | `TestHistoricalCacheExpiryProperties` |
| 旧关键词格式 | `efd531a`、`524a00b` | 旧 `config.json` 使用 `["关键词"]`，新代码改用 `{text,source}` 对象 | 0–5 个确定性生成的字符串数组；对象数组 | 字符串数组按序 1:1 解码为 `Keyword{Text}` 且 `Source==""`；对象形式保留 source | `TestHistoricalKeywordListCompatibility` |
| 旧 RSS 源回退 | `efd531a`、`524a00b` | 旧配置只有 `rss.url`；多源代码不能丢掉它 | 显式 feeds、仅 legacy URL、两者皆空 | `rss.feeds` 优先；仅 URL 时合成 `{ID:"ns",Name:"NodeSeek"}`；均空返回 nil；返回值为防御性拷贝 | `TestHistoricalFeedFallbackProperties` |
| 作者兼容 | `efd531a`、`524a00b` | Linux.DO 用 `dc:creator`，NodeSeek 用 `creator` | 仅 creator、仅 dc、两者都有、都空 | `dc:creator` 优先，否则 `creator`，都空返回空串 | `TestHistoricalCreatorCompatibility` |
| 邮件开关 | `011a2f5` | 修复前“已配置”不检查 `disabled` | host/收件人/disabled 的全部 8 种组合 | `emailEnabled()` 当且仅当 host 非空、收件人非空、未禁用 | `TestHistoricalEmailEnabledGateProperties` |

## 3. Release CI 的声明性属性（`5638b61` + `f1eaf04`）

`.github/workflows/release.yml` 由测试内的最小结构与解析器解析为 job/step/matrix 模型
（不下载 YAML 依赖，不把注释当步骤；`run: |` 块按缩进整体读取）。`TestHistoricalReleaseWorkflowContract`
对真实仓库数据断言：

1. `env.GOFLAGS == "-mod=readonly"`。
2. `test` 与 `build` 两个 job 各**恰好一个** `Download and verify dependencies` 步骤，且其脚本同时包含
   `go mod download`、`go mod verify`、`git diff --exit-code -- go.mod go.sum`；该步骤位于
   `Test` / `Build` 之前。两处 `Set up Go` 均使用 `cache-dependency-path: go.sum`。
3. `Test` 运行 `go test -race ./...`，`Vet` 运行 `go vet ./...`（`f1eaf04`）。
4. `build.matrix` 与 `supportedPlatforms` 双向相等、无重复；每个平台经生产 `assetNameFor`
   得到的资产名与 workflow 的 `name="${appName}-${GOOS}-${GOARCH}${ext}"` 约定成对，
   Windows 必须追加 `.exe`；构建注入 `main.version/commit/buildTime` 且 `CGO_ENABLED: "0"`；
   上传 artifact 的名称使用同一 matrix 的 goos/goarch。
5. `publish` 依赖 `build`；`Generate checksums.txt` 在 `Upload assets` 之前，包含 `sha256sum`
   与 `checksums.txt`，其“期望二进制数量”等于 matrix 条目数；上传使用 `gh release upload` 且
   上传 `dist/*`（因此包含更新器要求的 `checksumsAssetName`）。

`TestHistoricalReleaseDependencyFiles` 额外锁定 `5638b61` 的直接原因：`go.sum` 必须存在、
包含实际依赖，且 `.gitignore` 不得再忽略它。

`TestHistoricalReleaseWorkflowMutations` 从真实 workflow 文本/模型自动生成 10 个结构变体，逐个证明
上述检查是“承重”的：删除 test 或 build 的依赖门、把依赖门移到 Test 之后、删掉
`go mod verify`、从 matrix 删除 updater 支持的平台、重复 matrix 条目、把 `sha256sum` 换成
`echo`、把数量门从 6 改成 7、把上传步骤挪到 checksums 生成之前、篡改资产名前缀。
文本变体都会重新解析，而不是只做全文件字符串搜索。

## 4. 未覆盖项与具体原因

1. **启动邮件“失败不阻断主流程”与“仅在 emailEnabled 时发送”**：这两条逻辑位于 `main()`，
   会读取可执行文件目录配置并进入调度循环，没有可注入 seam；生产源码在本任务中只读，未重构。
   本任务只对 `sendTestEmail` 的协议/正文属性与 `emailEnabled` 的 AND 门做自动化，启动门控
   以 diff 静态举证。
2. **`cad876b` 的纯视觉 CSS（颜色、圆角、过渡、阴影删除）**：不做整模板快照，以免把审美细节
   固化为易碎断言；只断言 diff 中可解释的结构（viewport、`h1`、分区标签）与语义字段。
3. **`494d10f` 的关键词快照并发加固**：真实数据竞争需要运行（尤其 `-race`）才能观测；
   本次 YOLO 验收只编译。既有 `telegram_menu_test.go` 的并发测试覆盖相邻状态，但
   `checkRSS` 读取关键词的快照路径未新增运行时属性。
4. **更新器安装前的 tag/asset/checksum 复核**：该契约由 `524a00b` 引入，`update_test.go`
   已覆盖（缺 checksums、校验和变化、下载失败、降级拒绝等）。本任务不重复，仅在发布端断言
   workflow 产出/上传 checksums 与资产名一致。
5. **`8c3cb24`、`3062498`**：分别为初始提交与 Go 版本升级，无 bug；不构造属性。
6. **README 陈旧描述**：`README.md` 第 7 条“关键词匹配：大小写敏感”与 `6076927` 之后的
   代码/diff 矛盾；README 属于只读范围，未修改，在此记录为文档缺口。
7. 所有新增测试按 YOLO 只编译、未运行，因此不声称任何红绿结果；`TestHistoricalKeywordMatcherOldCounterexamples`
   中的“旧实现失败”是对旧算法所做的静态/运行期断言，而非对已运行测试结果的声称。

## 5. 构建级验收

实际执行的命令与结果记录在任务 `result.txt`。结论是“构建级通过，测试未跑”：
`go build -o /dev/null ./...`、`go test -run '^$' ./...`（仅编译测试）、`go vet ./...`、
`gofmt`（仅两个新增 Go 文件）与 `git diff --check` 均无错误。未执行常规测试、fuzz 或
其他测试套件。
