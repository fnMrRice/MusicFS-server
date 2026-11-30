# 曲库收藏与最近播放

Server 保存整个曲库的收藏与历史。持有相同部署令牌的设备可读写同一份数据。路径均以 `/api/v1` 开头，协议定义见 [OpenAPI](../contracts/openapi.yaml) 与 [HTTP Schema](../contracts/http.schema.json)。

收藏和最近播放使用普通歌单的条目表。通过 `GET /playlists/favorites`、`GET /playlists/recently-played` 取得曲库内的固定身份、类型和当前修订，再用 `GET /playlists/{id}/snapshots/{revision}` 读取曲目及最近播放的实际来源。普通歌单的类型为 `user`。特殊歌单只提供当前修订，过期返回 410。

收藏的身份是曲目。无来源曲目也可收藏。收藏请求只需曲目编号，同曲目的多个来源共用一条收藏，播放时跟随当前默认。最近播放保存实际来源；开启独立历史的内容类型交给对应插件写入历史。

## 收藏

| 请求 | 行为 |
| --- | --- |
| `GET /library/favorites?limit=50&cursor=...` | 按收藏时间倒序分页，时间相同按曲目 ID 排序 |
| `PUT /library/favorites/{trackId}` | 保存的曲目，可选固定来源，返回收藏条目 |
| `DELETE /library/favorites/{trackId}` | 取消收藏，204；重复删除仍成功 |
| `DELETE /library/favorites` | 清空收藏，204 |

重复 PUT 保留原收藏时间。每个曲库最多收藏 20,000 首，达到限制返回 `RATE_LIMITED`。离线的来源保留收藏及资料，播放时检查来源是否可用。

## 最近播放

| 请求 | 行为 |
| --- | --- |
| `GET /library/recently-played?limit=50&cursor=...` | 返回曲库最近播放的来源曲目，按最近一次确认时间倒序分页 |
| `POST /library/recently-played` | 报告实际开始播放；必填 `sourceTrackId`、`playbackSessionId`、`attemptId`，成功返回条目 |
| `DELETE /library/recently-played/{sourceTrackId}` | 删除此曲目的播放记录，204 |
| `DELETE /library/recently-played` | 清空记录及对应去重凭据，204 |

客户端仅在播放器实际发出 `playing` 后报告；点击播放按钮、创建播放会话、预加载流、请求 Range 或收到播放描述都不构成最近播放。Server 校验播放会话尚未停止／过期、attempt 是当前 attempt，且播放资源与来源曲目一致。Server 无法证明用户听到了声音，此事件是经播放会话校验的客户端确认。

在 `POST /playback/sessions` 创建会话时，客户端可提交 `playbackOrigin`，标明曲目加入队列时所在的页面。必填的 `kind` 支持 `playlist`、`album`、`artist`、`search`、`library`、`queue`、`recommendation`、`favorites`、`recent` 和 `folder`。`id` 是 MusicFS 页面资源编号，`name` 是当时的显示名称，`query` 是搜索词。已知对应平台资源时可填写 `providerInstanceId` 和 `platformId`。例如从网易云歌单入队时，可同时保存歌单名称、MusicFS 歌单编号和网易云原始歌单编号。

会话描述保留这个上下文，seek 或切换音源时沿用。播放器报告实际开始后，确认响应和最近播放列表返回 `playbackOrigin`。同一来源从新页面再次播放会以新会话的上下文更新历史。缺少上下文的历史省略该字段。

每个播放会话最多记录一次；同会话的重试、暂停后继续、seek 或 recover 后的新 attempt 不会重复刷新最近播放时间。会话已经记入某来源后，跨来源恢复也不增加第二条历史，改用另一 `sourceTrackId` 报告返回 `CONFLICT`。新建会话并实际开始播放才更新同一 `sourceTrackId` 的时间；列表中每个来源曲目最多出现一次。请求不接受客户端时间戳，使用 Server 时间。重复报告已停止／过期或被替换的 attempt 仍返回相应失效／冲突错误，不能借幂等绕过校验。

保留最近 90 天、最多 1,000 首来源曲目；读取或报告时清理超期及超量条目，离线期间不运行独立的定时删除任务。去重凭据最多留到对应播放会话到期。显式删除同时删除对应去重凭据；删除后，如客户端为仍有效会话再次报告新的 `playing`，记录可重新出现。删除不会停止播放，也不会删除音乐文件。

## 分页、权限和错误

两个列表返回 `{items, nextCursor, revision}`，每个条目包含 `musicTrack`、`track`、`forcedSourceTrackId` 与 `recordedAt`；`track` 复用来源曲目 Schema，包含当前资料和可用性，无来源时返回 null。`recordedAt` 在收藏中表示首次收藏时间，在最近播放中表示本次 Server 确认时间。

`limit` 为 1～100，默认 50；`nextCursor=null` 表示结束。游标绑定集合种类、集合修订和音乐库修订，有效期 10 分钟。集合增删、最近播放顺序变化或音乐库修订改变后，旧游标返回 `CURSOR_EXPIRED`（410）；客户端应清空原分页结果并刷新，不能把新旧修订追加到同一列表。可在同一修订中重复取得同一后续页；不声明未知或未计算的总数。游标每个曲库最多同时保留 2,048 个，超额返回 `RATE_LIMITED`。清空或删除会同时撤销该集合已有游标。

全部接口要求登录；写请求另要求允许的 Origin。PUT、DELETE 为天然幂等操作，最近播放 POST 以有效播放会话去重，均不另要求 `Idempotency-Key`。不支持的查询参数、重复查询参数、空游标、非法分页和多余 JSON 字段返回 `INVALID_ARGUMENT`。
