# 在线平台账号控制面扩展 v1

已验证的账号可在 `view.membershipTier` 中给出 `free`、`vip` 或 `svip`。网易云在登录或重新校验时读取个人资料的 `vipType`，其中 0 表示普通账号，11 表示 VIP。若登录响应缺少该字段或返回无法识别的值，插件会在请求的时间和频率限制内尝试读取同一用户的官方公开资料。两档付费会员都可使用通用 VIP 标志。只有同一份资料同时报告有效的超级会员权益（`vipRights.redplus.rights=true` 且 `vipCode=300`）才细分为 SVIP。未知值、未经验证的身份以及已退出的账号均省略该字段。常规账号状态读取直接使用本次校验的结果。

机器定义：[账号 Worker Schema](account.schema.json)；与在线资料 Schema 并列校验本扩展的方法。

`provider.online.account` 方法，沿用 `OnlineHello` 已绑定的 userId / instanceId、逐请求 taskId / timeoutMs 和精确上下文回显。当前资料协议修订为 online-declared-v4，包含[插件身份与名称](../../../plugins/plugin-identity.md)；所有业务调用使用本 Worker 当前已校验账号，调用方不能通过 accountRef 指定或冒用其他账号。accountRef 保留为空是控制通道身份约束，不表示匿名执行。旧匿名和 v2 Worker 的握手不再兼容。

请求为 `{context, request}`；`request` 包含 action、可选 loginId、userToken、developerToken、secret。动作包括 state、begin、poll、complete、cancel、check、logout，以及仅 Host 可用的 restore、signalCancel。后两者不可经 HTTP 调用。signalCancel 在网络轮询仍在执行时标记挑战取消；loginId 为 * 时立即阻止并取消在途业务请求，且不占普通业务并发槽，正式 cancel 随后收尾；不向 HTTP 返回其临时结果。

响应为 `{context, value: {view, secret?, displayCount?, recommendationBinding?}}`。view 遵循 [HTTP 账号 Schema](../../platform-account.schema.json) 的 View；secret 是只允许实例隔离的受控通道传输的凭据对象（内置为内存流，显式外部模式为 stdio），Host 去除后才能返回 HTTP。Host 加密持久化凭据，重启时通过 restore 将账号恢复为 unverified。首次访问已恢复的网易云来源时 Host 自动发送 check，Worker 核对账号后返回 signedIn。请求或响应不能记录到普通日志。

可选 `displayCount` 为插件提供的 `{value, unit, localizedUnits}`，与账号结果一并刷新；在线插件依据本 Worker 已验证、未过期的登录状态报告用户统计，包含合法的零值。默认单位及其译名由插件提供，Host 不根据实例数、所属用户 ID 或功能分类生成统计。Host 单独解析并校验展示统计，非法时清除统计但不使其他有效账号操作失败；管理列表只读取缓存，不发起账号 RPC；Worker 停止、账号状态过期或结果省略统计时不继续展示旧值。统计不包含凭据，不改变账号授权边界；HTTP 账号 View 保持原结构，由管理列表单独返回展示统计。旧 Worker 省略字段时不展示；严格解码的新 Worker 与 Host 必须配套升级，旧 Host 会拒绝未知字段。

每个已绑定用户的 Provider 实例只绑定一个平台账号；切换账号先退出该实例账号，多个账号使用多个实例。三个平台独立隔离，不能将账号共享给 Scraper。返回 accountId 是绑定身份；Apple API 不提供 Apple ID，此处为本地随机 ID。

View 的可选 `avatarUrl` 是展示资料，与 `displayName` 一起返回；当前仅网易云从本人资料解析，地址规范与未支持平台的回退见[平台登录说明](../../../providers/platform-login.md)。头像随加密 secret 快照恢复，旧快照无此字段仍有效；缺失或无效头像不能导致登录失败。HTTP 客户端应容忍字段缺失，旧客户端可忽略；Worker 通道采用严格解码，新 Worker 与 Server 必须配套升级，旧 Host 不接受此新增字段。

登录网络请求只允许固定 HTTPS 平台域名、公开解析地址、固定路径和有界响应，不跟随任意重定向；QQ授权回跳只解析并检查约定域名、路径和 state。平台授权失败不使 MusicFS 会话失效。

当前没有账号事件推送，界面按受鉴权 GET / POST 查询状态。完整平台账号实测尚待用户授权；官方账号插件的 `account.login` 不标为已验证支持，`login.validation` 为 `liveAccountPending`。该状态由插件声明，不是通用协议固定值。

`provider.online.accountOptions` 使用 `{context}` 请求并精确回显作用域，返回 `{context, value: {method, configured, validation, developerToken?}}`。`method/validation` 必须与插件 `login` 声明一致；没有登录声明时只能返回 `none/false/notSupported`，不能附加令牌。该方法不要求已登录平台，但仍要求 MusicFS 用户与实例归属。可选开发者令牌仅延续 MusicKit 本人浏览器授权所需的公开客户端配置；内部凭据仍只走 `provider.online.account` 的私有状态字段。

View.revision 是每次有效登录的随机代次，恢复后首次校验也产生新值；同一登录的再次 check 保持不变。分页游标及在途推荐请求绑定该代次。业务入口未登录/未校验返回 PLATFORM_AUTH_REQUIRED，HTTP 映射 403；账号状态、登录、校验和退出入口不受业务登录门槛影响。

已校验且尚未过期的账号可在 `state` 的私有结果上返回 `recommendationBinding`，格式为 64 位小写十六进制。内置插件取本次登录生成的随机设备标识的 SHA-256 摘要。Host 使用绑定隔离每日推荐与历史快照。同一凭据重启后通过校验即可读取原有快照，同账号退出后重新登录会产生新绑定。插件省略该字段时，Host 使用当前登录代次。该绑定随内部状态读取，HTTP 账号视图和日志不包含此字段。

## 关联歌单

具有 `playlist.addTracks` 能力的 Worker 在已校验账号下处理以下请求。两种请求均包含 `context`、关联时的 `accountId`、歌单 `externalId` 和歌曲 `trackId`。插件在账号锁内核对当前账号，成功时回显完整的 `context`。

| RPC 方法 | 用途 | 成功响应的 `value` |
| --- | --- | --- |
| `provider.online.playlistTrackComposers` | 按歌曲编号读取候选版本的作曲署名 | `{trackId, composers}`，曲目编号与请求一致，缺少明确署名时列表为空 |
| `provider.online.addPlaylistTrack` | 向本人可写的歌单追加一首歌 | 操作成功时，已确认本次新添加返回 `true`。歌曲原已在歌单中或无法确定是否为本次新添加时返回 `false` |

网易云在候选曲目的歌名和专辑已匹配时才按需读取歌词中的作曲署名。歌曲不存在时，Host 跳过这个候选。遇到限流或临时错误时，后台任务可以重试。歌单列表或详情中的可选 `writable` 字段供客户端显示关联操作，实际写入前仍核对账号与目标歌单归属。见[歌单管理及上游接口依据](../../../library/source-playlists.md)。
