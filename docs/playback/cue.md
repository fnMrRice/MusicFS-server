# 整轨 CUE 分段与无缝播放

CD 专辑的多首曲目可指向同一个音频文件。Server 从已授权的本地来源一次裁出当前曲或首尾相接的多曲。顺序播放时，Web 和桌面端在曲界切换曲名、队列位置和曲内进度，保持同一条音频流。原文件、整轨标签和来源 ID 保持不变。副本文件树仍可播放完整文件。

## 从抓轨目录到队列

1. 在 Web 或桌面端创建 CD 专辑，选择抓轨目录并自动配置。核对分碟、曲序和绑定文件后保存并导入。分段播放需要可用的 FFmpeg 处理器和客户端支持的输出格式。
2. 自动配置读取 CUE 中的 `FILE` 和 `INDEX 01`。每个文件有独立时间轴，曲号可以不连续。已绑定的分段曲目在 [作品详情](../library/works.md#cd-分碟资料)中同时携带包内相对路径 `source` 和 `cue`。独立文件若仅有一曲且从零开始，沿用整文件播放。
3. 客户端按选中的[本地副本](../library/work-packages.md)解析实际的 `sourceTrackId`。同源不同区间各自入队。换碟或换曲时使用目标曲的范围，文件树播放整轨时省略 `cue`。仅有曲名、没有已确认文件的条目不能直接播放。

旧专辑若只保存曲名，可从原抓轨目录重新生成带区间的草稿。单独重新导入文件包不会重写已有作品资料。

## 区间规则

每秒 75 帧。起点包含当前曲的 `INDEX 01`，终点不含同文件下一曲的 `INDEX 01`。因此下一曲的 `INDEX 00` 到 `INDEX 01` 之间的前间隙随上一曲播放。首曲前的隐藏音频仅能从原文件收听。每个文件的末曲省略 `endFrames`，播放至文件尾。详见 [SDK 解析规则](../../sdk/cuesheet/README.md)。

例如一张碟的两首曲目分别从 `00:00:00`、`03:20:05` 开始。第二曲的起点是 `(3 × 60 + 20) × 75 + 5 = 15005` 帧。作品保存以下曲目。

```json
[
  {"number": 1, "title": "序曲", "composer": "", "source": "Disc 1/album.flac", "cue": {"startFrames": 0, "endFrames": 15005}},
  {"number": 2, "title": "终曲", "composer": "", "source": "Disc 1/album.flac", "cue": {"startFrames": 15005}}
]
```

同一专辑内相同路径的区间不得重叠，可以首尾相接或留有空隙。仅最后一个区间可省略终点。未指定区间的绑定占用整个文件。保存作品只验证资料结构，实际文件时长在创建播放会话时验证。

## 创建、定位与恢复

以下是播放第二曲的 `POST /api/v1/playback/sessions` 请求正文。请求按现有流程携带认证和幂等键，来源 ID 从所选副本的音频节点读取。

```json
{
  "sourceTrackId": "example-source",
  "cue": {"startFrames": 15005},
  "capabilities": {"htmlAudio": true, "formats": [{"mime": "audio/mpeg", "canPlay": "probably"}]},
  "preferences": {"forceProcessing": false, "dspExecution": "client"}
}
```

- `cue` 存在时必须是对象。起点必填，终点若有必须大于起点。两者为整数，范围限 24 小时（6,480,000 帧）。无效或超出文件时长的区间返回 `INVALID_ARGUMENT`。无法确定文件时长、网络直通来源或处理器无法裁剪时返回 `UNSUPPORTED`，不会回退到完整文件。
- 服务端回显 `cue`，使用 `processed` 和 `timeRestart`。曲内范围从 0 开始，`seekableRange.endMs` 为区间长度向上取整到毫秒。首个播放尝试的 `positionOriginMs` 为 0。客户端使用会话流地址，禁止自行再加一次文件起点。
- `seek` 和同源 `recover` 的 `positionMs` 是曲内整数毫秒，必须小于 `endMs`。新尝试的 `positionOriginMs` 为请求位置，旧尝试失效。跨源 `recover-source` 返回 `RESTART_REQUIRED`，需明确选择目标来源的区间并重新创建会话。
- 文件版本、输出档案、分段起止帧和曲内偏移共同参与[处理缓存](processed-cache.md)的身份校验。整轨与显式从零帧至文件尾的分段也使用不同缓存键。区间变化时不能沿用先前的创建幂等键。

## 同源连续播放

Web 和桌面端从当前队列项向后收集同一来源、逐帧相接的可用曲目。顺序播放和列表循环可连续播放，到列表末尾停止收集。遇到来源变化、整文件、间隙、重叠或倒序，就在该项之前结束。单曲循环、随机播放和改变下一首的插队操作按实际播放顺序独立处理。手动选曲、定位或修改尚未播放的区间可能重开音频流。

以下示例从文件第 75 帧开始播放三曲。HTTP 和 [WebSocket](../contracts/control-channel.md) 使用相同的请求正文。

```json
{
  "sourceTrackId": "example-source",
  "cue": {"startFrames": 75, "endFrames": 143},
  "cueNext": [
    {"startFrames": 143, "endFrames": 286},
    {"startFrames": 286, "endFrames": 404}
  ],
  "capabilities": {"htmlAudio": true, "formats": [{"mime": "audio/mpeg", "canPlay": "probably"}]},
  "preferences": {"dspExecution": "client"}
}
```

- `cue` 表示首曲。`cueNext` 仅在有后续曲目时传入，含 1 至 998 个区间，全部使用请求中的 `sourceTrackId`。上一曲终点必须等于下一曲起点。仅末曲可省略终点。空数组、空值、缺失首曲、区间断开或越界都会返回 `INVALID_ARGUMENT`。
- Server 只向处理器提交总区间 `[75, 404)`。同一尝试内共用一次解码、裁剪和编码。客户端在曲界保持音频流和音效状态，可按[切歌设置](local-dsp.md#切歌淡出淡入)平滑降低和恢复音量。原录音中的静音和前间隙仍会保留。跨文件时另建会话。
- 创建、定位和同源恢复均回显完整的 `cue` 与 `cueNext`。客户端核对来源及每条分界。幂等键绑定所有曲界。音频缓存按总区间和会话内偏移区分，相同总区间可共用音频。恢复时仍须保留每条曲界。
- 连续播放期间按[续期规则](recovery.md)维持同一会话。客户端根据实际播放时钟推进队列，即使两次界面更新间跨过多条曲界，也以当前听到的曲目为准。

### 曲界淡变

无缝播放指音频连续交付。开启切歌淡变后，曲界前在当前曲内淡出，过界后在下一曲内淡入。两侧分别按所在曲目的长度限制淡变时长，短曲每侧最多占本曲一半。曲界处无需切换尝试或修改服务端缓存。关闭淡变或设为 0 时保留录音原有的音量变化。

### 时间换算

`seekableRange` 覆盖整段。每曲起点取 `ceil((本曲起始帧 - 首曲起始帧) × 1000 / 75)`，曲长取下一起点与当前起点之差。末曲用 `seekableRange.endMs` 代替下一起点，至少保留一个可定位的整数毫秒。由此避免逐曲取整累积误差。

| 曲目 | 文件帧区间 | 会话内毫秒区间 | 显示时长（毫秒） |
| --- | --- | --- | --- |
| 第一曲 | [75, 143) | [0, 907) | 907 |
| 第二曲 | [143, 286) | [907, 2814) | 1907 |
| 第三曲 | [286, 404) | [2814, 4387) | 1573 |

例如拖到第三曲的 300 毫秒处，`seek.positionMs` 为 `2814 + 300 = 3114`。新尝试回显 `positionOriginMs = 3114`。客户端将该起点与新流已播放时间相加，再减去当前曲起点即可显示曲内进度。同源恢复使用相同坐标。

FFmpeg 在源采样率下先裁剪，再重采样和定位。48 kHz 下每个 CUE 帧对应 640 个 PCM 帧。精确边界指编码前的 PCM，MP3 编码器的延迟和尾部补帧只影响整条流的首尾。

## 复验

在 Server 根目录设置 `MUSICFS_FFMPEG` 和 `MUSICFS_FFPROBE` 为工具绝对路径，运行以下命令。检查真实工具用例没有跳过。

```sh
go test -count=1 -v ./plugins/decoder/ffmpeg -run Cue
go test -count=1 -v ./tests/integration/playback ./tests/unit/processedcache -run 'Cue|TrackTransition|PlaybackWebSocket|HTTPKeepAlive'
go test -count=1 ./tests/contract/plugins ./tests/contract/api ./tests/integration/workpackages ./tests/integration/works -run 'Cue|CDDisc|WorkDisc|CDAlbumDraft'
```

[真实音频测试](../../tests/integration/playback/cue_segment_test.go)用三个不同频率的合成片段核对实际输出、定位和复读。[处理器测试](../../plugins/decoder/ffmpeg/pipeline_cue_test.go)另核对采样边界和有状态处理。

[连续播放测试](../../tests/integration/playback/cue_continuity_test.go)把两处曲界放在持续发声的位置。完整播放、第二曲定位、第三曲恢复以及末曲播到文件尾的 HTTP 音频，均与绕过会话缓存、单独裁剪同一总区间的 FFmpeg 输出逐字节比较。[授权测试](../../tests/integration/playback/cue_run_authorization_test.go)检查缓存范围、恢复分界和幂等重放。
