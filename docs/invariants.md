# NodeSeek RSS Monitor 不变量审计

基线 `f1eaf04`。范围包括版本查询、进程启动和定时、配置、RSS、通知、Telegram、更新、构建发布八个可观测子系统。生产文件的分母为基线中 **10 个非测试 Go 文件、`go.mod`、`go.sum` 和 1 个发布工作流，共 13 个**。另外审阅 5 个仓库说明、示例及忽略规则文件，以及 5 个现有测试文件的覆盖入口。全覆盖指下列文件与路径均有审阅记录。

## 1. 结论与判定标准

RSS 使用整条缓存记录表示本轮处置结果。部分通知成功、Cron 重叠、发送后持久化失败再重启，都可以重复投递。配置改动先进入内存，再保存快照，保存失败后内存和磁盘仍可能分离。更新检查能校验下载字节，并在 Unix 上尝试回滚。回滚失败时，旧进程仍然运行，而磁盘上的可执行文件可能已换成新版本。版本比较在明确的输入域上有序，解析器与发布脚本接受的输入域不同。

| Status | 判定标准 |
| --- | --- |
| 证明 | 对写明的域与前提给出分支穷尽、归纳或序关系证明。 |
| 有界枚举 | 局部模型的状态图在给定上限内已穷尽。 |
| 反例 | 给出违反该命题的实现路径与结果，部分由脚本打印。 |
| 外部前提 | 已定位本地检查、依赖版本或接口调用。端到端性质还依赖外部系统。 |
| 未证明 | 可追溯到实现，但当前证据不足以建立所列性质。 |

每行分配一个主 status。具有条件的证明只在该条件下计入。反例行按被推翻的命题计数，一个命题可有多条轨迹。

## 2. 文件与可观测路径矩阵

| 生产文件 | 已审阅的可观测路径 | 对应命题 |
| --- | --- | --- |
| [main.go](../main.go) | CLI、目录初始化、启动通知、首轮检查、ticker/Cron | ST-01 至 ST-04、RSS-07 |
| [config.go](../config.go) | 目录、历史 JSON、文件替换、源选择、渠道开关、聊天权限 | ST-01、CFG-01 至 CFG-07、N-01、TG-01 |
| [rss.go](../rss.go) | HTTP/XML、关键词、缓存加载与清理、键迁移、通知重试与保存 | CFG-07、RSS-01 至 RSS-09、N-01 |
| [notify.go](../notify.go) | SMTP、通知组装、启动与条目通知、收件人和摘要 | N-01 至 N-04 |
| [telegram_bot.go](../telegram_bot.go) | API 封装、长轮询、偏移、命令、关键词/邮件更改 | CFG-04、CFG-05、N-02、TG-01 至 TG-03、TG-08 |
| [telegram_menu.go](../telegram_menu.go) | 回调、页面和边界、编辑恢复、输入生命周期、更新线程 | CFG-04、CFG-05、TG-01、TG-03 至 TG-09、V-01、U-03 至 U-05 |
| [update.go](../update.go) | Release 校验、资源匹配、下载、确认、备份、启动清理 | V-01、U-01 至 U-07、REL-01 |
| [update_platform_unix.go](../update_platform_unix.go) | 备份先行、替换、进程重启与回滚 | U-05、REL-03 |
| [update_platform_windows.go](../update_platform_windows.go) | `.new` 的替换与手动提示路径 | U-06、REL-03 |
| [version.go](../version.go) | 默认构建元数据、解析、优先级比较 | ST-01、V-01 至 V-03 |
| [go.mod](../go.mod) | Go 最低版本 1.27.3，Cron 和 gomail 的固定版本 | ST-02、N-04、REL-02、REL-03 |
| [go.sum](../go.sum) | Cron、gomail、quotedprintable 的模块及 go.mod 哈希 | REL-02 |
| [.github/workflows/release.yml](../.github/workflows/release.yml) | 版本门禁、测试任务、六平台构建、汇总及上传 | V-03、REL-01 至 REL-03 |

| 其余基线文件 | 审阅用途 |
| --- | --- |
| [CLAUDE.md](../CLAUDE.md)、[README.md](../README.md) | 发布契约、历史配置、定时、去重、菜单、更新行为。与实现的偏差见 ST-01、CFG-02、RSS-03、RSS-09、U-05。 |
| [config.example.json](../config.example.json)、[example-rss.xml](../example-rss.xml)、[.gitignore](../.gitignore) | 示例同时含旧 URL 与新 feeds，示例 XML 含 GUID、CDATA、DC 作者，忽略规则区分本地配置、默认缓存与构建产物。 |
| [config_test.go](../config_test.go)、[rss_test.go](../rss_test.go) | 配置/缓存往返、历史回退、原子写、关键词、假 RSS 与格式化。 |
| [telegram_menu_test.go](../telegram_menu_test.go)、[update_test.go](../update_test.go)、[release_workflow_test.go](../release_workflow_test.go) | 假 Telegram 与 Release 服务、回调边界、并发 map、下载/回滚；矩阵测试以文本检查平台集合和命名前缀。所有 Go 测试仅编译。 |

## 3. 命题清单

### 启动、定时和配置

| ID | Status | 命题与实现位置 | 证明边界或反例 |
| --- | --- | --- | --- |
| ST-01 | 证明 | `main` 的版本参数提前返回。常规路径依次得出目录、清理更新文件、加载配置/缓存，并在注册定时器前调用首轮 RSS。 [main.go:12–74](../main.go#L12-L74) | 扫描参数时遇到三个受支持的版本参数之一即返回，后续语句不可达。常规路径中目录或配置失败会终止。启用的启动邮件和 Telegram 通知同步等待，返回错误只记日志，之后启动轮询 goroutine 再首查。README 的“立即”仍要经过这些同步步骤。 |
| ST-02 | 外部前提 | 正 `interval_seconds` 优先；否则非空 `cron` 交给默认解析器。 [main.go:71–106](../main.go#L71-L106) · [config.go:220–230](../config.go#L220-L230) | 有效 ticker 在同一 goroutine 串行检查，处理慢时 Go ticker 可丢 tick。已核对本地 cron v3.0.1 的 `New`、`standardParser`、`startJob`，默认时区为 `time.Local`，解析含五字段与描述符，独立 goroutine 执行到期任务。实际 DST、主机时间变更、作业完成时间依赖外部条件。 |
| ST-03 | 反例 | 「调度有效才会首查」。 [main.go:65–105](../main.go#L65-L105) | 秒数为 0、Cron 为空时，首轮 `checkRSS` 已返回才报配置错误。同样，非法 Cron 要等首轮之后才被拒绝。首轮可已有通知或落盘。 |
| ST-04 | 反例 | 「正秒数一定可传给 ticker」。 [config.go:46–52](../config.go#L46-L52) · [main.go:77–79](../main.go#L77-L79) | 64 位 `int` 上用人工值 `9223372037` 秒，乘 `time.Second` 越过 `MaxInt64` 并回绕成负数，`time.NewTicker` panic。32 位 `int` 先在 JSON 解码拒绝该值。 |
| CFG-01 | 证明 | 通常启动时的历史关键词数组和单一 RSS URL 有确定迁移规则。 [config.go:29–43](../config.go#L29-L43) · [config.go:94–117](../config.go#L94-L117) · [config.go:155–171](../config.go#L155-L171) | 新进程的配置是零值。纯字符串数组的每项追加为 `{Text:s, Source:""}`，对象数组直接替换；全量保存按当前结构输出对象数组（空值可为 `null`）。`Feeds` 非空时复制列表；否则非空旧 URL 包装为 `ns` 源。直接对已有切片再次解码旧字符串数组会追加，正常启动无第二次加载。 |
| CFG-02 | 反例 | 「配置加载成功意味着 feed 和关键词有效且能匹配」。 [config.go:94–105](../config.go#L94-L105) · [config.go:155–171](../config.go#L155-L171) · [rss.go:172–187](../rss.go#L172-L187) · [telegram_bot.go:516–554](../telegram_bot.go#L516-L554) | `feeds:[{}]` 满足长度条件，遮住合法旧 URL，随后拉取空 URL 失败。未知关键词来源 `lost` 可从文件进入，且在没有该 ID 的配置中永不匹配。加载也接受重复、空文本与未知 JSON 字段；保存只重编码已知字段。旧命令只把已知 ID 或 `all` 识别为来源，其他首词进入全源文本。 |
| CFG-03 | 有界枚举 | 快照保存只发布完整模型版本；写入失败保持该次替换前的路径值。 [config.go:108–152](../config.go#L108-L152) | §5 的 2 个写者、3 个版本，检查所有到达边。文件系统前提见 CFG-06。 |
| CFG-04 | 反例 | 「保存报错意味着 RAM 回滚，重试同一添加会补保存」。 [telegram_bot.go:536–586](../telegram_bot.go#L536-L586) · [telegram_menu.go:625–651](../telegram_menu.go#L625-L651) · [telegram_menu.go:672–688](../telegram_menu.go#L672-L688) | 新增 `apple` 已入 RAM，保存失败，磁盘保留旧配置。再次新增遇到精确重复直接返回，未调用 `saveConfig`。删除也可先改 RAM 再报错；重设邮件开关每次都会再尝试保存。 |
| CFG-05 | 反例 | 「两个成功的并发保存会把最新内存状态留在磁盘」。 [config.go:108–152](../config.go#L108-L152) | A 快照 v1，B 快照后先落盘 v2，A 再替换为 v1。当前生产配置改动由单个同步 Telegram 轮询驱动，异步更新工作不改配置。该反例针对帮助函数并发调用的保证；缓存保存经 Cron 可遇到同类快照倒序。 |
| CFG-06 | 证明 | 满足同目录原子 rename 语义的文件系统上，`writeFileAtomic` 发布旧/新完整文件。 [config.go:119–153](../config.go#L119-L153) | §5 的阶段归纳。前提为单路径、已有完整旧文件（或初始缺失）、无外部写者，失败的 rename 保留目标路径，模型观察正常文件名而非临时名。Go 的非 Unix rename 不承诺同样原子性。文件 `Sync` 后仍无目录 `Sync`；断电后的目录项及删除临时文件成功率未证明。 |
| CFG-07 | 反例 | 「配置与缓存独立持久化」。 [main.go:30–36](../main.go#L30-L36) · [config.go:108–116](../config.go#L108-L116) · [rss.go:60–125](../rss.go#L60-L125) · [rss.go:272–275](../rss.go#L272-L275) | 如果本地配置误将 `cache_file` 设为 `config.json`，加载缓存与加载配置指向同一个路径。常规配置 JSON 无 `items` 时得到空缓存；首轮最终保存成功即用缓存 JSON 替换配置 JSON，即便没有任何条目。下次启动读到的配置字段为零值。两条持久化路径互异是独立性的前提。 |

### RSS 和通知

| ID | Status | 命题与实现位置 | 证明边界或反例 |
| --- | --- | --- | --- |
| RSS-01 | 证明 | 常规 feed 级错误不会中止遍历；`checkRSS` 返回最终的缓存保存结果。 [rss.go:172–206](../rss.go#L172-L206) · [rss.go:233–275](../rss.go#L233-L275) | GET、非 200、读或 XML 错误逐源 `continue`。已取得响应时相应路径关闭 body。通知错误逐项继续，匹配项的即时保存错误只记录日志，最终 `return saveCache()` 可为 nil，即使没有成功处理任何源。以各调用返回且无 panic 为前提。 |
| RSS-02 | 反例 | 「成功解码的 RSS 条目都具有 GUID，超出 32 MiB 一定被报告为超限」。 [rss.go:17–47](../rss.go#L17-L47) · [rss.go:183–211](../rss.go#L183-L211) | `<rss><channel><item><title>apple</title></item></channel></rss>` 解码后 GUID 是空串。有限读取没有 `limit+1` 哨兵，合法小 XML 后接超限的普通空白可得到可解码前缀。`GetCreator` 优先非空 `DCCreator` 字段，但 Go 1.27.4 XML 解码的 `unmarshalPath` 按字段顺序先匹配无命名空间限制的 `Creator`，它也能接收 DC 的同名元素。`link` 和 `pubDate` 保留文本，RSS 可用性及格式由上游提供。 |
| RSS-03 | 证明 | 关键词命中等价于非空词元列表中的每个词元，都在小写标题或小写描述之一中作为子串出现。 [rss.go:133–158](../rss.go#L133-L158) · [rss.go:164–179](../rss.go#L164-L179) | 选源以 `Source == "" || Source == feed.ID`；对每个词组的循环，基例未看任何词元，归纳步在缺失词元时停止，否则保留此前全命中的条件。全走完就追加原关键词。空白词组跳过，同一关键词可在输出中重复。大小写按 Go `ToLower`，没有 Unicode 归一化、词边界或 HTML 清洗。README 的大小写敏感说法与实现有差异。 |
| RSS-04 | 反例 | 「`ID + ":" + GUID` 区分每个源的每条帖子」。 [config.go:155–171](../config.go#L155-L171) · [rss.go:210–219](../rss.go#L210-L219) | 同一源的两篇无 GUID 条目都用 `ns:`。若允许 ID 自带冒号，人工对 `(a:b,c)` 与 `(a,b:c)` 也共用 `a:b:c`。至少需稳定、非空、唯一且无分隔符的源 ID，以及源内唯一、稳定的非空 GUID，才能对正常命名空间证明单射。 |
| RSS-05 | 证明 | 单执行者、无重载、对同一已存在的命名空间键，重复查看始终跳过匹配和通知。 [rss.go:210–227](../rss.go#L210-L227) · [rss.go:252–274](../rss.go#L252-L274) | §4 对任意观察序列的归纳，要求其他条目的旧键迁移不会删除该键。在前提内 RAM 去重独立于磁盘保存成败。 |
| RSS-06 | 有界枚举 | 已缓存则跳过；命中且报告失败的检查自身不写入标记；无失败路径包括零启用渠道；未命中直接标记。 [rss.go:210–274](../rss.go#L210-L274) | §4 的单键、两次检查、两渠道，外加可选一次重启；按边检查及检查串行无重启无通知错误时最多投递一次。 |
| RSS-07 | 反例 | 「每个已匹配条目对每个渠道至多投递一次」。 [rss.go:210–274](../rss.go#L210-L274) · [main.go:88–101](../main.go#L88-L101) · [telegram_bot.go:218–231](../telegram_bot.go#L218-L231) | §4 有三条模型轨迹，分别为部分送达、成功后缓存遗失、两个 Cron 检查先后看到缺键。另外，两个 Telegram 聊天若一成一败，会重试整个列表。没有每渠道或每收件人的持久收据；通知端的错误也可能发生在服务接受之后。 |
| RSS-08 | 反例 | 「旧 GUID 缓存迁移与 feed 顺序无关，且兼容键永不与新键重叠」。 [rss.go:210–227](../rss.go#L210-L227) | RAM 初始有旧键 `42`，两个源都出现 `42`，第一个源认领并删除裸键，第二个进入正常处理；对调源的次序会换掉被跳过的源。若裸 GUID 本身为 `ns:42`，其查找也可读中另一个条目的命名空间键。迁移沿用旧时间戳，最终保存前异常退出可能丢掉迁移。 |
| RSS-09 | 反例 | 「缓存运行中会在 30 天自动逐项过期」。 [rss.go:60–125](../rss.go#L60-L125) · [rss.go:210–219](../rss.go#L210-L219) | 仅加载时剔除 `now.Sub(ts) > 720h`。恰在边界、未来时间戳都保留。进程跨过 30 天继续命中键仍跳过；重启加载时剔除后若条目再次出现，则可再次通知。读错、坏 JSON、`items:null` 均留下空 map，可能重发。 |

| ID | Status | 命题与实现位置 | 证明边界或反例 |
| --- | --- | --- | --- |
| N-01 | 反例 | 「发送计数为人实际收到的成功次数，重新启用通知会补发历史命中」。 [config.go:173–185](../config.go#L173-L185) · [rss.go:233–268](../rss.go#L233-L268) | 关闭 SMTP 与 Telegram 时命中项也写缓存且 `totalSent++`。再次启用后已有键照样跳过。开关判断与网络发送未合并到同一锁内，已经开始的投递可以继续完成。菜单显示 `Email.Disabled`，实际开启还需要 SMTP host 与收件人。 |
| N-02 | 证明 | Telegram 广播按当次聊天列表快照逐个尝试；无失败时返回 nil，否则返回最后一个错误。 [telegram_bot.go:218–231](../telegram_bot.go#L218-L231) | 对循环前缀归纳，`lastErr` 初值 nil，成功保持，失败覆盖；前提为每次调用都返回。重复配置的 chat ID 会收到重复尝试，返回值丢弃单独的收件人结果。 |
| N-03 | 未证明 | 输出能在所有下游渲染器中正确显示。 [notify.go:175–198](../notify.go#L175-L198) · [notify.go:206–220](../notify.go#L206-L220) · [notify.go:386–438](../notify.go#L386-L438) · [notify.go:467–512](../notify.go#L467-L512) | 邮件把动态字段直接格式化到 HTML，按 `{title}`、`{source}` 的顺序替换主题。Telegram 转义四类字符、将摘要粗略去标签并截断 300 rune 再附加省略号；整条消息和链接仍依赖客户端解释。未验证 SMTP 客户端渲染或 Telegram 接受长度。 |
| N-04 | 外部前提 | 通知返回成功后，终端用户实际看到内容。 [notify.go:195–202](../notify.go#L195-L202) · [notify.go:421–429](../notify.go#L421-L429) · [telegram_bot.go:101–140](../telegram_bot.go#L101-L140) | SMTP 使用固定版本 gomail 的 `NewDialer/DialAndSend`。`smtp.secure` 只解码，未传给拨号器；依赖以端口 465 启用 SSL，其他端口视服务的 STARTTLS 能力升级。拨号 10 秒限制不覆盖后续所有 I/O。Telegram 主要根据 JSON `ok` 判断，HTTP 状态单独不能决定成功。SMTP 与 Telegram 的接受应答均无法推出终端用户已读。 |

### Telegram 轮询、命令与菜单

| ID | Status | 命题与实现位置 | 证明边界或反例 |
| --- | --- | --- | --- |
| TG-01 | 证明 | 生产消息入口先验 chat 白名单，再对增/删、邮件设置与安装等操作检查发送者。 [config.go:187–217](../config.go#L187-L217) · [telegram_bot.go:307–376](../telegram_bot.go#L307-L376) · [telegram_menu.go:449–500](../telegram_menu.go#L449-L500) · [telegram_menu.go:755–778](../telegram_menu.go#L755-L778) | 对各写入口枚举，命令、敏感回调和关键词输入分别经相应 guard。私聊需非零且等于 chat 的用户 ID；其他 chat 类型查显式管理员列表。依赖 Telegram 身份字段、单进程静态允许列表、正常非零用户 ID；配置若含管理员 0，非私聊分支没有单独的零值保护。`dispatchCommand` 等底层帮助函数依赖上游授权。 |
| TG-02 | 外部前提 | 长轮询中处理顺序和偏移能与 Telegram 服务同步。 [telegram_bot.go:234–290](../telegram_bot.go#L234-L290) | 每进程偏移从 0 起，请求 timeout 30 秒，client 35 秒，读上限 8 MiB。成功的本地偏移取旧值与最大 `update_id+1` 中较大者（假设 Go `int` 不溢出），批内按返回顺序同步处理 message 后 callback。请求/解码/API 错误保留偏移并等 5 秒。下一次请求确认和重新接收取决于服务；偏移与处理结果均无持久事务，回复失败也会继续。 |
| TG-03 | 反例 | 「命令只影响发令者自己的输入提示；Bot 后缀须匹配」。 [telegram_bot.go:293–363](../telegram_bot.go#L293-L363) | `splitCommand` 去掉首词中从 `@` 起的后缀，不核对 bot 名。普通多人白名单群中 A 正等关键词，B 发只读 `/help`，第 355 行清除整 chat 提示。非属主 `/cancel` 也可落入这个清理分支，回复却是“没有待取消的操作”。 |
| TG-04 | 证明 | 对每个非 nil 回调，应用尝试一次 `answerCallbackQuery`。 [telegram_menu.go:464–502](../telegram_menu.go#L464-L502) | 无消息、聊天拒绝、数据前缀拒绝、敏感权限拒绝各调用一次后返回。其余路径统一调用一次再分派。回调确认错误被忽略，只证明调用次数，要求处理能走到该调用。 |
| TG-05 | 证明 | 已知消息 ID 优先原地编辑；重复内容视为成功，一次编辑调用最多触发一次补发。 [telegram_bot.go:198–215](../telegram_bot.go#L198-L215) · [telegram_menu.go:555–584](../telegram_menu.go#L555-L584) | 编辑成功或匹配 `not modified` 返回；命中三类 API 描述之一尝试补发一次，并在成功后只重绑匹配的关键词提示。消息 ID 为 0 直接发送，其他错误仅记录。这个上限属于一次调用，多次并发编辑仍可各自补发。 |
| TG-06 | 证明 | 对支持的平台整数宽度，正常生成的回调值在 1 至 64 字节；分页以最多 8 项显示。 [telegram_menu.go:16–101](../telegram_menu.go#L16-L101) · [telegram_menu.go:188–289](../telegram_menu.go#L188-L289) · [telegram_menu.go:416–424](../telegram_menu.go#L416-L424) | 回调只有 ASCII 固定前缀加页号/索引（至多 19 位十进制）、10 位 hex 删除摘要或 16 位 hex nonce。分页域取 `0 <= n <= MaxInt-7`，向上取整至少一页，clamp 后 `0 <= start <= end <= n`，间距至多 8。该结论适用于内部生成的按钮，任意传给 `cbButton` 的 UTF-8 字节串可在截断时切断字符。 |
| TG-07 | 反例 | 「删除按钮总能唯一定位该关键词」。 [telegram_menu.go:99–102](../telegram_menu.go#L99-L102) · [telegram_menu.go:249–261](../telegram_menu.go#L249-L261) · [telegram_menu.go:625–651](../telegram_menu.go#L625-L651) | 历史文件可有两个相同条目，会生成相同摘要；点第二个按钮仍先删第一个。任意不同关键词对的空间也大于摘要的 40 位空间，单射无从保证。正常命令的精确判重并不消除历史歧义。 |
| TG-08 | 证明 | 串行生产入口在一个 chat 最多保留一个关键词提示；未过期且属主相同的非空普通文本才越过输入 guard。 [telegram_bot.go:307–340](../telegram_bot.go#L307-L340) · [telegram_menu.go:586–606](../telegram_menu.go#L586-L606) · [telegram_menu.go:695–799](../telegram_menu.go#L695-L799) | 初始空 map，按 chat 覆盖、删除、懒过期、重绑不改变基数上界。成功读取返回副本，`now.After(expires)` 时删除，恰在截止时间仍有效。属主普通文本先清除再复核权限与写入，保存失败也消耗提示。重启清空内存状态。 |
| TG-09 | 未证明 | 任意并发入口和任意 API 响应都保持菜单视图与输入状态一致。 [telegram_menu.go:573–580](../telegram_menu.go#L573-L580) · [telegram_menu.go:715–778](../telegram_menu.go#L715-L778) · [telegram_menu.go:822–909](../telegram_menu.go#L822-L909) | map 访问有锁，`peek`、`clear`、编辑 RPC 分别执行。轮询串行之外还有异步更新编辑，补发可重绑输入提示。无整段事务或视图世代号；未穷举回调、网络返回、超时与重绑的交错。更新确认的几个明确边界见 U-03、U-04。 |

### 版本、更新与发布

| ID | Status | 命题与实现位置 | 证明边界或反例 |
| --- | --- | --- | --- |
| V-01 | 证明 | `compareVersions` 在双方可解析的域上给出全预序，`updateAvailability` 仅允许优先级更高的候选，或在当前构建不可解析时允许人工确认。 [version.go:44–150](../version.go#L44-L150) · [telegram_menu.go:431–443](../telegram_menu.go#L431-L443) | §6 给出顺序嵌入及证明。比较相等的 build metadata 可不同。当前不可解析包含 `dev` 以及任何解析错误；候选不可解析时一定拒绝。 |
| V-02 | 反例 | 「解析器恰好接受 SemVer 2.0.0，且任意合法版本排序一致」。 [version.go:44–118](../version.go#L44-L118) | `01.2.3`、`1.2.3-alpha..1`、`1.2.3+` 均能解析。合法的超长核心数字可能被 `Atoi` 拒绝。合法的超长数字预发布标识被当作字符串，具体反例见 §6。 |
| V-03 | 反例 | 「发布工作流与更新器接受同一套 tag」。 [.github/workflows/release.yml:34–46](../.github/workflows/release.yml#L34-L46) · [version.go:44–76](../version.go#L44-L76) | 对正常单行 tag，工作流要求 `v` 前缀、三段无前导零且无后缀，运行时接受无 `v` 或带 build metadata 的版本。反方向上 `v18446744073709551616.0.0` 可以通过正则，却超过运行时核心数字范围。 |
| U-01 | 证明 | 从正常更新入口，达到 `installBinary` 前目标资产、重新核对的 tag 与校验和都已验证。 [update.go:239–304](../update.go#L239-L304) · [update.go:309–344](../update.go#L309-L344) · [update.go:430–491](../update.go#L430-L491) | 顺序控制流的每个失败分支都在安装前返回。由资产元数据、Content-Length 与实际复制长度三处检查 100 MiB 上限。复制同时对字节计算 SHA256，校验、权限设置均成功才返回同目录临时文件。要求临时文件从校验结束到 rename 未被外部改动。资源 URL、远端信任和机器可执行性见 U-02、REL-03。 |
| U-02 | 外部前提 | 发布来源、元数据与制品的真实性。 [update.go:119–235](../update.go#L119-L235) · [update.go:434–469](../update.go#L434-L469) | API 要求 HTTP 200、非空 tag、非 draft/预发行标志；准备/安装另走版本门禁。资产名精确匹配并取第一个；checksum 表取有效 64 位 hex（字符）行的 basename，重复键后来覆盖，需有目标条目。校验和走 1 MiB 带哨兵限额，Release JSON 只解码 4 MiB 限定流中的一个值。下载地址取响应字段，校验和与制品来自同一个发布信任域，没有独立签名验证。 |
| U-03 | 证明 | 单一确认记录只能被相同 chat/message/user 按 nonce 成功消费一次。 [update.go:347–426](../update.go#L347-L426) · [telegram_menu.go:806–815](../telegram_menu.go#L806-L815) · [telegram_menu.go:862–898](../telegram_menu.go#L862-L898) | 互斥下先查 nonce、`now.After(Expires)` 和三元组，再在同一临界区删除。对同一插入记录，下一次 take 必空；错三元组不消费未过期项，过期懒清理。记录创建时有效期 10 分钟；检查的是取出时刻。CAS 只串行化这个进程里的菜单安装，后台检查和非交互帮助函数不经过该 gate。安装失败会消费确认，需重新检查。 |
| U-04 | 反例 | 「界面最后一次检查对应最终确认，补发后按钮仍对应新消息」。 [telegram_menu.go:562–581](../telegram_menu.go#L562-L581) · [telegram_menu.go:822–859](../telegram_menu.go#L822-L859) · [update.go:374–419](../update.go#L374-L419) | 同一用户同一气泡发起两次检查，旧请求稍后返回可覆盖新确认和页面。若确认页面编辑返回“消息找不到”，补发按钮含原 nonce，绑定仍是旧 message ID，新气泡的确认被拒绝。旧气泡上的检查与编辑无世代同步，修复依赖用户重新打开菜单或重查。 |
| U-05 | 反例 | 「Unix 的 `exec` 失败必然回滚磁盘版本」。 [update_platform_unix.go:14–39](../update_platform_unix.go#L14-L39) · [update.go:510–549](../update.go#L510-L549) · [telegram_menu.go:897–906](../telegram_menu.go#L897-L906) | 备份失败时拒绝替换；备份成功后同目录 rename 安装。如果 `exec` 失败且回滚 rename 也报错，返回未回滚，旧进程仍跑，路径可能是新文件。即使 `exec` 成功也只完成进程镜像替换，无法保证新进程初始化成功。 |
| U-06 | 反例 | 「Windows 更新失败一定保留之前待替换的 `.new`」。 [update_platform_windows.go:13–25](../update_platform_windows.go#L13-L25) · [telegram_menu.go:888–895](../telegram_menu.go#L888-L895) | 旧 `.new` 删除成功、随后 rename 失败，待替换文件会消失；运行程序路径本次未写。成功只报告已校验并要求手工替换，`restartProcess` 明确返回不支持。 |
| U-07 | 反例 | 「更新临时文件在所有错误后都消失，启动只清理已经过期的文件」。 [update.go:259–302](../update.go#L259-L302) · [update.go:474–477](../update.go#L474-L477) · [update.go:510–567](../update.go#L510-L567) | 下载/备份各失败路径尝试关闭与删除，`Remove` 失败被忽略。启动按同目录名称模式清理 temp/backup，无年龄或进程归属判定，也不会清理配置写入的 `.tmp-*` 或 Windows `.new`。实例 A 更新时实例 B 启动，B 可清理 A 正在使用的路径；应用锁均为进程内。 |

| ID | Status | 命题与实现位置 | 证明边界或反例 |
| --- | --- | --- | --- |
| REL-01 | 证明 | 发布矩阵与更新器识别的资产文件名一致。 [.github/workflows/release.yml:86–151](../.github/workflows/release.yml#L86-L151) · [update.go:87–117](../update.go#L87-L117) · [version.go:17](../version.go#L17) | 静态比对得到两侧集合均为 `{linux,darwin,windows} × {amd64,arm64}`，各项一次。共同前缀为 `nodeseek-rss-monitor-`，后接 OS、架构，两端只给 Windows 加 `.exe`。现有测试核对矩阵和命名表达式，人工另核对后缀条件。 |
| REL-02 | 外部前提 | 只有通过测试与六项构建的正式 Release 才会有完整发布制品。 [.github/workflows/release.yml:3–84](../.github/workflows/release.yml#L3-L84) · [.github/workflows/release.yml:86–105](../.github/workflows/release.yml#L86-L105) · [.github/workflows/release.yml:153–183](../.github/workflows/release.yml#L153-L183) | 事件为已发布/手动，手动查 Release 标志；作业按 `test → build → publish`，用 Go 模块文件定版本，验证依赖，构建注入 tag、commit、UTC 时间，归并后检查数量 6，生成 `checksums.txt`，对既有 Release 执行 `--clobber`。实际产物收集、六文件集合、上传可见性与失败后状态取决于 Actions/GitHub；单一上传命令无跨资产原子性保证。 |
| REL-03 | 未证明 | 所有平台的初始化、运行与自更新均符合本机行为。 [config.go:81–105](../config.go#L81-L105) · [update_platform_unix.go:1–39](../update_platform_unix.go#L1-L39) · [update_platform_windows.go:1–25](../update_platform_windows.go#L1-L25) · [.github/workflows/release.yml:126–143](../.github/workflows/release.yml#L126-L143) | 发布设 `CGO_ENABLED=0`，本次构建主机目标。Unix 文件的 build tag 是 `!windows`，更新资产仅查六平台表，表外 OS 不保证可编译。生产无自定义 `init()`；进入 `main` 前已有包级 map、锁、客户端和构建变量。目录取 `os.Executable` 的 Dir，无额外 symlink 解析；路径权限、符号链接、时区、打开文件上的 rename、Windows 文件锁均需分别验证。 |

## 4. RSS 缓存与重试状态机

**域与前提。** 固定一个条目和一个未碰撞的命名空间键 `k`。每次进入检查时 feed 都成功返回该条目。模型初始无缓存及投递记录。两次检查 A、B 可以串行，也可以重叠。串行模式允许在 A 返回后、B 开始前重启一次。匹配结果和启用渠道在单一场景中固定；邮件和一个 Telegram chat 作为两个渠道，各渠道可返回成功、未投递而报错、已投递而报错或停用。单次检查内不等待固定退避，下一次看到缺键时重新尝试。模型用一次替换近似每次 `saveCache`，缓存快照与替换分离的交错可用 §5 审查。

**状态。** `S = (M, D, qA, qB, E, T, r, lost, fs, fn)`。内存 `M` 和磁盘 `D` 是键存在位；`qi` 取 `waiting, lookup, notify, mark-unmatched, mark-match, early-save, final-save, done`。`E,T ∈ {0,1,2}` 是两个渠道的累计投递次数。`r`、`lost`、`fs`、`fn` 分别记录是否重启、重启是否丢键、是否经历保存错误与通知错误，用于约束检查和见证。初始 `M=D=E=T=0`、布尔观察位为假，A 可查，B 根据串行/重叠在等待/可查状态。

| 迁移 | 条件及效果 | Go 对应 |
| --- | --- | --- |
| 启动 B 或重启后启动 B | 串行且 A 已完成。重启令 `M' = D`，保留外部已投递次数 | [main.go:30–36](../main.go#L30-L36) · [rss.go:74–105](../rss.go#L74-L105) |
| 查键 | 已在 `M` 则去最终保存；缺键按匹配进入投递或标记未命中。无占位写入 | [rss.go:210–233](../rss.go#L210-L233) |
| 投递 | 依本次各渠道结果累计次数。任一渠道报错就去最终保存；否则进入命中标记。无启用渠道为真空成功 | [rss.go:236–254](../rss.go#L236-L254) |
| 写标记 | `M'=1`。命中立即保存后还要最终保存；未命中直接待最终保存 | [rss.go:256–274](../rss.go#L256-L274) |
| 保存 | 成功令 `D'=M`，失败令 `D'=D`。无论即时保存成功或失败都仍可执行最终保存 | [rss.go:108–124](../rss.go#L108-L124) · [rss.go:261–275](../rss.go#L261-L275) |

任意可达边 `S → S'` 中，`(qi=lookup ∧ M=1) ⇒ (qi'=final-save ∧ (E',T')=(E,T))`；`(qi=notify ∧ anyErr) ⇒ (qi'=final-save ∧ M'=M)`；无错时 `qi'=mark-match`，随后 `M'=1`。这些是 RSS-06 的有限性质。错误分支的 `M'=M` 只描述当前边，另一任务可能早已写入同一键。脚本同时检查保存的磁盘位、重启恢复及串行场景在无重启且累计无通知错误时的 `E,T <= 1`。

**RSS-05 的任意长度证明。** 在一个执行者、无缓存重载、无旧键冲突的域内，对任意 `n >= 0` 次后续条目观察做归纳。基例 `n=0`，键已存在，没有后续尝试。归纳步中，其他条目只改其自己的非冲突键；同一键走 `exists → continue`，既不发送也不删除。保存只读取 RAM map。因此每一步后键仍在且关于该键的通知尝试增量为零。该证明也解释了变更关键词时，已缓存未命中的旧条目不会重新匹配。

**RSS-07 的否证。** 所声称的性质为 `∀ traces, ∀ channel c, delivered(c) ≤ 1`。人工条目 `(source=ns, GUID=42, title=apple)` 固定匹配，两渠道启用，存在以下可达轨迹。

1. A 邮件成功、Telegram 报错且未投递，A 保持缺键。B 仍看到该条目，两渠道成功。终态邮件 2、Telegram 1。
2. A 两渠道成功并标记 RAM，立即和最终保存都失败；B 在重启后从无键磁盘状态开始，两渠道成功。终态两个渠道各 2。若未重启且 RAM 键仍在，B 会跳过。
3. A 缺键后投递，B 在 A 标记前也已完成缺键判断。两次通知都成功，最终磁盘是有键状态，两个渠道各 2。Cron 的独立作业允许这段交错，cacheMu 只锁 map 的各次读写。

边界包含再观察同一条目这一条件。Feed 不再列出条目、外部服务持续失败、应用终止，都可能使投递永远无法完成。脚本省略多键迁移、TTL、接收者粒度、磁盘快照倒序及服务端保留策略，生产路径分别由 RSS-08、RSS-09、N-02、CFG-05、N-04 支撑。

## 5. 配置发布与文件原子性状态机

**域与前提。** 一个已存在的有效配置文件、一个进程。内存修订号代表完整配置值；任意数据内容在模型中只按修订编号区别。比较磁盘路径的可见值，假定无外部文件写者且同目录 rename 成功时原子替换，失败时保留原目标。用两名抽象写者 A、B 覆盖保存帮助函数可能的交错，并允许一个正常串行写者前缀作为失败见证。单个写者做一次真实改值、捕获快照及一次保存尝试。

**状态。** `S = (M, D, qA, sA, qB, sB)`，`M,D,si ∈ {0,1,2}`。初始修订号为 0。`qi` 取 `mutate, snapshot, replace, ok, failed`。写阶段 `replace` 聚合了创建临时文件到 rename 的成功或错误，不模拟临时名与 crash recovery。生产 `Config` 字段可由新增、删除或开关更改，修订号仅表示变更先后，应用里没有该字段。

| 迁移 | 效果 | Go 对应 |
| --- | --- | --- |
| 改内存 | 持写锁更新，释放后 `M'=M+1` | [telegram_bot.go:536–586](../telegram_bot.go#L536-L586) · [telegram_menu.go:625–651](../telegram_menu.go#L625-L651) · [telegram_menu.go:672–686](../telegram_menu.go#L672-L686) |
| 捕获快照 | 读锁中序列化，`si'=M`，先解锁再 I/O | [config.go:108–117](../config.go#L108-L117) |
| 发布或失败 | 成功令 `D'=si`，失败令 `D'=D`；两者均不改 `M` | [config.go:121–153](../config.go#L121-L153) |

CFG-03 检查 `∀ S→S', 0 ≤ D' ≤ M' ≤ 2`，并要求 `snapshot_i ⇒ si'=M`、`replace_i.ok ⇒ D'=si`、其他边 `D'=D`。由有界轨迹否证 `∀ op: error ⇒ M_after = M_before`（CFG-04）以及 `∀ traces: 两次保存都成功 ⇒ D_final = M_final`（CFG-05）。例如，A 新增关键词后保存失败，盘仍为 0、RAM 为 1。若 A 已快照 v1、B 捕获 v2，B 先成功替换再轮到 A，磁盘 v1 而 RAM v2。CFG-05 对生产缓存路径也有对应：Cron 检查 A 序列化旧 map 后放开 `cacheMu`，B 再标记条目并保存新 map，最后 A 的旧快照仍可在最后落盘。

**CFG-06 的任意长度证明。** 初始目标路径含完整旧字节串。对任意长度的写操作交错按文件阶段归纳。创建、写、文件同步、关闭、改模式和错误清理只操作各自的临时路径；写返回 nil 时 Go `File.Write` 保证已写完指定字节。归纳步中，错误返回前未改目标路径，成功 rename 则在一个发布点把可见路径切换到完整快照。因而在前提内，任何时刻读取目标路径只能看到某次完整发布的字节。归纳不约束发布的版本次序，也没有推出断电后的目录持久性。目标本来缺失时同理，首次成功替换前目标保持缺失。

## 6. SemVer 比较的序证明

令 `P` 为当前 Go 平台上所有经 `parseSemver` 返回成功的字符串。记 `Atoi(s)` 成功时的值为 `n`，把任意预发布字段映射为排序键 `(0,n)`；失败时用 `(1,s)`，以 Go 字节字典序比较 `s`。整个版本的排序键先取核心 `(major,minor,patch)`，再取预发布字段序列。对有预发布字段的版本，以序列字典序比较（共同前缀相同则短序列在前）。无预发布字段用一个高于所有预发布序列的标记。标签原文（包括构建后缀）不参与比较。

对任意 `x,y ∈ P`，若核心段不同，`compareInt` 返回首个不同段的符号；若核心段相等，无预发布的两分支与标记顺序一致。两者都有预发布时，对任意公共前缀长度做归纳。基例零字段，尚无决策。第 `i` 个字段按数值类别、数值或原字符串比较，分支与字段排序键完全一致；相等则归纳到下一字段。先耗尽时用长度决定，字段总数有限，故必终止。如此得到 `cmp(x,y)=sign(order(key(x),key(y)))`。整数序、字节序、有限序列的字典序复合是全序，原字符串的键映射给出全预序。于是对任意 `x,y,z∈P`，有 `cmp(x,x)=0`、`cmp(x,y)=-cmp(y,x)`，且 `cmp(x,y)≤0 ∧ cmp(y,z)≤0 ⇒ cmp(x,z)≤0`。相同优先级的原字符串可以不同。

当输入是格式合法的 ASCII SemVer、核心数字和纯数字预发布字段均能用 Go `int` 表示，且 `Atoi` 会拒绝其中的非纯数字字段时，这个构造符合 SemVer 的数值、字典序和长度规则。下面两个合法输入对超出该证明域。

- `1.2.3--2` 和 `1.2.3-1`。Go 把合法的非纯数字标识 `-2` 解析为有符号整数，排在 `1` 前。SemVer 将纯数字 `1` 排在非纯数字 `-2` 前。
- `1.2.3-18446744073709551616` 和 `1.2.3-0a`。第一个预发布字段溢出，两者按字符串比较，`"1" > "0"`。SemVer 将第一个作为纯数字，排在 `0a` 前。

版本更新所用的“不降级”采用实现的优先级关系，其 SemVer 一致性受上述域约束。

## 7. 复查命令、计数与剩余边界

在仓库根目录运行：

```text
python3 docs/check_invariants.py
```

脚本依赖 Python 3.9+ 标准库。广度优先搜索对每个场景一直到队列为空，并输出最短轨迹中的一条；状态计数按场景去重，迁移计数含动作各自的边，最大深度为最远可达状态的最短路径长。每个有限结论由所有已到达边检查；要求存在的反例对终态谓词进行搜索，缺失或断言错误时非零退出。它用人工数据，依赖上述从 Go 路径到抽象迁移的对应关系。

| 检查 | 有界域 | 可达状态 | 迁移 | 最大最短深度 |
| --- | --- | ---: | ---: | ---: |
| RSS | 串行/重叠各 5 个场景，每组 1 个不匹配、4 个命中时的渠道组合；1 键、2 次检查、2 渠道、至多 1 次重启 | 1283 | 2737 | 11 |
| 配置 | 2 个写者、3 个内存版本、每次保存 2 种结果，包含全部相互交错 | 51 | 74 | 6 |

共 46 条命题，分为 **16 条完整的条件内证明、2 条有界枚举、20 条反例、5 条外部前提、3 条未证明**。模型搜索得到其中 3 条反例命题的 5 条见证轨迹。外部前提涉及时钟和调度、SMTP/Telegram 投递、轮询协议、发布来源和工作流行为。未证明项为 N-03 的全输入渲染正确性、TG-09 的所有交错下视图一致性、REL-03 的跨平台运行和文件语义。模型、Go 主机编译及 vet 均无法穷尽这些性质。真实外部服务、断电/文件系统故障注入、跨平台运行、竞态/常规/fuzz 测试均在本次验证范围之外。
